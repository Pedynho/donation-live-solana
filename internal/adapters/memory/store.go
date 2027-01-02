// Package memory is an in-memory Store, used by tests and by STORE=memory.
package memory

import (
	"context"
	"sort"
	"sync"
	"time"

	"github.com/Pedynho/donation-live-solana/internal/app"
	"github.com/Pedynho/donation-live-solana/internal/domain"
)

// Store keeps everything in maps behind one mutex, so RecordDonation is atomic.
type Store struct {
	mu        sync.Mutex
	charges   map[string]domain.Charge
	byRef     map[string]string
	donations map[string]domain.Donation
	alerts    map[string]domain.Alert
	cursors   map[string]string
}

// New makes an empty store.
func New() *Store {
	return &Store{charges: map[string]domain.Charge{}, byRef: map[string]string{},
		donations: map[string]domain.Donation{}, alerts: map[string]domain.Alert{}, cursors: map[string]string{}}
}

var _ app.Store = (*Store)(nil)

func (s *Store) CreateCharge(_ context.Context, c domain.Charge) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.charges[c.ID] = c
	s.byRef[c.Reference] = c.ID
	return nil
}

func (s *Store) GetCharge(_ context.Context, id string) (domain.Charge, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.charges[id]
	if !ok {
		return domain.Charge{}, app.ErrNotFound
	}
	return c, nil
}

func (s *Store) DeleteExpiredCharges(_ context.Context, before time.Time) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for id, c := range s.charges {
		if c.Status == domain.ChargePending && c.ExpiresAt.Before(before) {
			delete(s.charges, id)
			delete(s.byRef, c.Reference)
			n++
		}
	}
	return n, nil
}

func (s *Store) MarkChargeSeen(_ context.Context, id, sig string, at time.Time) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.charges[id]
	if !ok {
		return false, app.ErrNotFound
	}
	if !c.MarkSeen(sig, at) {
		return false, nil
	}
	s.charges[id] = c
	return true, nil
}

func (s *Store) ChargeByReference(_ context.Context, refs []string) (domain.Charge, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, r := range refs {
		if id, ok := s.byRef[r]; ok && s.charges[id].Status != domain.ChargePaid {
			return s.charges[id], nil
		}
	}
	return domain.Charge{}, app.ErrNotFound
}

func (s *Store) RecordDonation(_ context.Context, d domain.Donation, a *domain.Alert) (app.RecordDonationResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, dup := s.donations[d.Signature]; dup {
		return app.RecordDonationResult{Created: false}, nil
	}
	if d.ChargeID != "" {
		c, ok := s.charges[d.ChargeID]
		if !ok {
			return app.RecordDonationResult{}, app.ErrNotFound
		}
		if c.Status == domain.ChargePaid {
			return app.RecordDonationResult{}, app.ErrChargeAlreadyPaid
		}
		c.MarkPaid(d.Signature, d.CreatedAt)
		s.charges[c.ID] = c
	}
	s.donations[d.Signature] = d
	if a != nil {
		s.alerts[a.ID] = *a
	}
	return app.RecordDonationResult{Created: true}, nil
}

func (s *Store) DonationExists(_ context.Context, sig string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.donations[sig]
	return ok, nil
}

func (s *Store) GetDonation(_ context.Context, sig string) (domain.Donation, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d, ok := s.donations[sig]
	if !ok {
		return domain.Donation{}, app.ErrNotFound
	}
	return d, nil
}

func (s *Store) CreateAlert(_ context.Context, a domain.Alert) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.alerts[a.ID] = a
	return nil
}

func (s *Store) GetAlert(_ context.Context, id string) (domain.Alert, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, ok := s.alerts[id]
	if !ok {
		return domain.Alert{}, app.ErrNotFound
	}
	return a, nil
}

func (s *Store) UpdateAlert(_ context.Context, a domain.Alert, from domain.AlertStatus) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	cur, ok := s.alerts[a.ID]
	if !ok {
		return app.ErrNotFound
	}
	if cur.Status != from {
		return app.ErrConflict
	}
	s.alerts[a.ID] = a
	return nil
}

func (s *Store) AlertsByStatus(_ context.Context, st domain.AlertStatus, limit int) ([]domain.Alert, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []domain.Alert
	for _, a := range s.alerts {
		if a.Status == st {
			out = append(out, a)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].ID < out[j].ID
		}
		return out[i].CreatedAt.Before(out[j].CreatedAt)
	})
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (s *Store) GetCursor(_ context.Context, addr string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cursors[addr], nil
}

func (s *Store) SetCursor(_ context.Context, addr, sig string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cursors[addr] = sig
	return nil
}
