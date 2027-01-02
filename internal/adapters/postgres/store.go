// Package postgres is the Store adapter on PostgreSQL (pgx).
package postgres

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Pedynho/donation-live-solana/internal/app"
	"github.com/Pedynho/donation-live-solana/internal/domain"
)

//go:embed migrations/*.sql
var migrations embed.FS

// Store implements app.Store.
type Store struct{ DB *pgxpool.Pool }

var _ app.Store = (*Store)(nil)

// Open connects, waits for the database (up to timeout) and applies migrations.
func Open(ctx context.Context, url string, timeout time.Duration) (*Store, error) {
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		return nil, err
	}
	deadline := time.Now().Add(timeout)
	for {
		if err = pool.Ping(ctx); err == nil {
			break
		}
		if time.Now().After(deadline) {
			pool.Close()
			return nil, fmt.Errorf("postgres not reachable: %w", err)
		}
		time.Sleep(500 * time.Millisecond)
	}
	s := &Store{DB: pool}
	if err := s.Migrate(ctx); err != nil {
		pool.Close()
		return nil, err
	}
	return s, nil
}

// Migrate applies embedded migrations in order, once each.
func (s *Store) Migrate(ctx context.Context) error {
	if _, err := s.DB.Exec(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (version INTEGER PRIMARY KEY, applied_at TIMESTAMPTZ NOT NULL DEFAULT now())`); err != nil {
		return err
	}
	names, err := fs.Glob(migrations, "migrations/*.sql")
	if err != nil {
		return err
	}
	sort.Strings(names)
	for _, name := range names {
		base := strings.TrimPrefix(name, "migrations/")
		v, err := strconv.Atoi(strings.SplitN(base, "_", 2)[0])
		if err != nil {
			return fmt.Errorf("migration %s: %w", base, err)
		}
		sql, _ := migrations.ReadFile(name)
		err = pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
			if _, err := tx.Exec(ctx, `LOCK TABLE schema_migrations IN EXCLUSIVE MODE`); err != nil {
				return err
			}
			var done bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM schema_migrations WHERE version=$1)`, v).Scan(&done); err != nil || done {
				return err
			}
			if _, err := tx.Exec(ctx, string(sql)); err != nil {
				return fmt.Errorf("migration %s: %w", base, err)
			}
			_, err := tx.Exec(ctx, `INSERT INTO schema_migrations(version) VALUES ($1)`, v)
			return err
		})
		if err != nil {
			return err
		}
	}
	return nil
}

// Close releases the pool.
func (s *Store) Close() { s.DB.Close() }

const chargeCols = `id, streamer_id, donor_name, message, asset, amount_units, reference, status, created_at, expires_at, paid_at, COALESCE(signature,''), seen_at, COALESCE(seen_signature,'')`

func scanCharge(row pgx.Row) (domain.Charge, error) {
	var c domain.Charge
	var asset, status string
	err := row.Scan(&c.ID, &c.StreamerID, &c.DonorName, &c.Message, &asset, &c.Amount.Units, &c.Reference,
		&status, &c.CreatedAt, &c.ExpiresAt, &c.PaidAt, &c.Signature, &c.SeenAt, &c.SeenSignature)
	if errors.Is(err, pgx.ErrNoRows) {
		return c, app.ErrNotFound
	}
	c.Amount.Asset, c.Status = domain.Asset(asset), domain.ChargeStatus(status)
	return c, err
}

func (s *Store) CreateCharge(ctx context.Context, c domain.Charge) error {
	_, err := s.DB.Exec(ctx, `INSERT INTO charges (id, streamer_id, donor_name, message, asset, amount_units, reference, status, created_at, expires_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`,
		c.ID, c.StreamerID, c.DonorName, c.Message, string(c.Amount.Asset), c.Amount.Units, c.Reference, string(c.Status), c.CreatedAt, c.ExpiresAt)
	return err
}

func (s *Store) GetCharge(ctx context.Context, id string) (domain.Charge, error) {
	return scanCharge(s.DB.QueryRow(ctx, `SELECT `+chargeCols+` FROM charges WHERE id=$1`, id))
}

func (s *Store) DeleteExpiredCharges(ctx context.Context, before time.Time) (int, error) {
	tag, err := s.DB.Exec(ctx, `DELETE FROM charges WHERE status = 'pending' AND expires_at < $1
		AND NOT EXISTS (SELECT 1 FROM donations d WHERE d.charge_id = charges.id)`, before)
	if err != nil {
		return 0, err
	}
	return int(tag.RowsAffected()), nil
}

func (s *Store) MarkChargeSeen(ctx context.Context, id, sig string, at time.Time) (bool, error) {
	tag, err := s.DB.Exec(ctx, `UPDATE charges SET seen_at=$2, seen_signature=$3
		WHERE id=$1 AND status='pending' AND seen_at IS NULL`, id, at, sig)
	if err != nil {
		return false, err
	}
	if tag.RowsAffected() == 1 {
		return true, nil
	}
	if _, err := s.GetCharge(ctx, id); err != nil {
		return false, err
	}
	return false, nil
}

func (s *Store) ChargeByReference(ctx context.Context, refs []string) (domain.Charge, error) {
	return scanCharge(s.DB.QueryRow(ctx, `SELECT `+chargeCols+` FROM charges WHERE reference = ANY($1) AND status <> 'paid' ORDER BY created_at LIMIT 1`, refs))
}

// RecordDonation writes donation, charge status and alert in one transaction; a repeated
// signature changes nothing.
func (s *Store) RecordDonation(ctx context.Context, d domain.Donation, a *domain.Alert) (app.RecordDonationResult, error) {
	var res app.RecordDonationResult
	err := pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		var charge *string
		if d.ChargeID != "" {
			charge = &d.ChargeID
		}
		tag, err := tx.Exec(ctx, `INSERT INTO donations (signature, charge_id, streamer_id, donor_name, message, asset, amount_units, anonymous, below_minimum, slot, block_time, created_at)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12) ON CONFLICT (signature) DO NOTHING`,
			d.Signature, charge, d.StreamerID, d.DonorName, d.Message, string(d.Amount.Asset), d.Amount.Units,
			d.Anonymous, d.BelowMinimum, int64(d.Slot), d.BlockTime, d.CreatedAt)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return nil
		}
		res.Created = true
		if charge != nil {
			tag, err := tx.Exec(ctx, `UPDATE charges SET status='paid', paid_at=$2, signature=$3 WHERE id=$1 AND status <> 'paid'`,
				d.ChargeID, d.CreatedAt, d.Signature)
			if err != nil {
				return err
			}
			if tag.RowsAffected() == 0 {
				res.Created = false
				return app.ErrChargeAlreadyPaid // rolls back the donation insert
			}
		}
		if a != nil {
			return insertAlert(ctx, tx, *a)
		}
		return nil
	})
	if err != nil {
		return app.RecordDonationResult{}, err
	}
	return res, nil
}

func (s *Store) DonationExists(ctx context.Context, sig string) (bool, error) {
	var ok bool
	err := s.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM donations WHERE signature=$1)`, sig).Scan(&ok)
	return ok, err
}

func (s *Store) GetDonation(ctx context.Context, sig string) (domain.Donation, error) {
	var d domain.Donation
	var asset string
	var charge *string
	var slot int64
	err := s.DB.QueryRow(ctx, `SELECT signature, charge_id, streamer_id, donor_name, message, asset, amount_units, anonymous, below_minimum, slot, block_time, created_at
		FROM donations WHERE signature=$1`, sig).Scan(&d.Signature, &charge, &d.StreamerID, &d.DonorName, &d.Message,
		&asset, &d.Amount.Units, &d.Anonymous, &d.BelowMinimum, &slot, &d.BlockTime, &d.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return d, app.ErrNotFound
	}
	if charge != nil {
		d.ChargeID = *charge
	}
	d.Amount.Asset, d.Slot = domain.Asset(asset), uint64(slot)
	return d, err
}

func insertAlert(ctx context.Context, tx pgx.Tx, a domain.Alert) error {
	url, mime, dur := audioCols(a.Audio)
	var sig *string
	if a.Signature != "" {
		sig = &a.Signature
	}
	_, err := tx.Exec(ctx, `INSERT INTO alerts (id, streamer_id, signature, donor_name, message, asset, amount_units, anonymous, test, tier, status, audio_url, audio_mime, audio_duration_ms, created_at, updated_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16)`,
		a.ID, a.StreamerID, sig, a.DonorName, a.Message, string(a.Amount.Asset), a.Amount.Units, a.Anonymous, a.Test,
		a.Tier, string(a.Status), url, mime, dur, a.CreatedAt, a.UpdatedAt)
	return err
}

func audioCols(au *domain.Audio) (*string, *string, *int) {
	if au == nil {
		return nil, nil, nil
	}
	return &au.URL, &au.Mime, &au.DurationMs
}

func (s *Store) CreateAlert(ctx context.Context, a domain.Alert) error {
	return pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error { return insertAlert(ctx, tx, a) })
}

const alertCols = `id, streamer_id, COALESCE(signature,''), donor_name, message, asset, amount_units, anonymous, test, tier, status, audio_url, audio_mime, audio_duration_ms, created_at, updated_at`

func scanAlert(row pgx.Row) (domain.Alert, error) {
	var a domain.Alert
	var asset, status string
	var url, mime *string
	var dur *int
	err := row.Scan(&a.ID, &a.StreamerID, &a.Signature, &a.DonorName, &a.Message, &asset, &a.Amount.Units,
		&a.Anonymous, &a.Test, &a.Tier, &status, &url, &mime, &dur, &a.CreatedAt, &a.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return a, app.ErrNotFound
	}
	if err != nil {
		return a, err
	}
	a.Amount.Asset, a.Status = domain.Asset(asset), domain.AlertStatus(status)
	if url != nil {
		a.Audio = &domain.Audio{URL: *url}
		if mime != nil {
			a.Audio.Mime = *mime
		}
		if dur != nil {
			a.Audio.DurationMs = *dur
		}
	}
	return a, nil
}

func (s *Store) GetAlert(ctx context.Context, id string) (domain.Alert, error) {
	return scanAlert(s.DB.QueryRow(ctx, `SELECT `+alertCols+` FROM alerts WHERE id=$1`, id))
}

func (s *Store) UpdateAlert(ctx context.Context, a domain.Alert, from domain.AlertStatus) error {
	url, mime, dur := audioCols(a.Audio)
	tag, err := s.DB.Exec(ctx, `UPDATE alerts SET donor_name=$2, message=$3, status=$4, audio_url=$5, audio_mime=$6, audio_duration_ms=$7, updated_at=$8
		WHERE id=$1 AND status=$9`, a.ID, a.DonorName, a.Message, string(a.Status), url, mime, dur, a.UpdatedAt, string(from))
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		if _, err := s.GetAlert(ctx, a.ID); err != nil {
			return err
		}
		return app.ErrConflict
	}
	return nil
}

func (s *Store) AlertsByStatus(ctx context.Context, st domain.AlertStatus, limit int) ([]domain.Alert, error) {
	if limit <= 0 {
		limit = 1000
	}
	rows, err := s.DB.Query(ctx, `SELECT `+alertCols+` FROM alerts WHERE status=$1 ORDER BY created_at, id LIMIT $2`, string(st), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.Alert
	for rows.Next() {
		a, err := scanAlert(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (s *Store) GetCursor(ctx context.Context, addr string) (string, error) {
	var sig string
	err := s.DB.QueryRow(ctx, `SELECT signature FROM chain_cursors WHERE address=$1`, addr).Scan(&sig)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return sig, err
}

func (s *Store) SetCursor(ctx context.Context, addr, sig string) error {
	_, err := s.DB.Exec(ctx, `INSERT INTO chain_cursors(address, signature, updated_at) VALUES ($1,$2,now())
		ON CONFLICT (address) DO UPDATE SET signature=EXCLUDED.signature, updated_at=now()`, addr, sig)
	return err
}
