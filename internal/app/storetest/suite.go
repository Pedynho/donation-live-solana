// Package storetest is a contract test suite every app.Store adapter must pass.
package storetest

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/Pedynho/donation-live-solana/internal/app"
	"github.com/Pedynho/donation-live-solana/internal/domain"
)

// Run executes the suite. newStore must return an empty store; prefix keeps ids unique per run.
func Run(t *testing.T, newStore func(t *testing.T) app.Store) {
	ctx := context.Background()
	t0 := time.Date(2027, 1, 1, 20, 0, 0, 0, time.UTC)
	uniq := fmt.Sprintf("%d", time.Now().UnixNano())

	charge := func(s app.Store, id string) domain.Charge {
		c := domain.Charge{ID: id + uniq, StreamerID: "default", DonorName: "Fulano", Message: "oi",
			Amount: domain.Amount{Asset: domain.SOL, Units: 500_000_000}, Reference: "ref-" + id + uniq,
			Status: domain.ChargePending, CreatedAt: t0, ExpiresAt: t0.Add(15 * time.Minute)}
		if err := s.CreateCharge(ctx, c); err != nil {
			t.Fatal(err)
		}
		return c
	}
	alert := func(id, sig string, at time.Time) domain.Alert {
		return domain.Alert{ID: id + uniq, StreamerID: "default", Signature: sig, DonorName: "Fulano", Message: "oi",
			Amount: domain.Amount{Asset: domain.SOL, Units: 500_000_000}, Tier: "default",
			Status: domain.AlertQueued, CreatedAt: at, UpdatedAt: at}
	}

	t.Run("charge by reference", func(t *testing.T) {
		s := newStore(t)
		c := charge(s, "c1")
		got, err := s.ChargeByReference(ctx, []string{"x", c.Reference, "y"})
		if err != nil || got.ID != c.ID || got.Amount != c.Amount || !got.ExpiresAt.Equal(c.ExpiresAt) {
			t.Fatalf("%+v %v", got, err)
		}
		if _, err := s.ChargeByReference(ctx, []string{"nope"}); !errors.Is(err, app.ErrNotFound) {
			t.Fatalf("want ErrNotFound, got %v", err)
		}
		if _, err := s.GetCharge(ctx, "missing"); !errors.Is(err, app.ErrNotFound) {
			t.Fatalf("want ErrNotFound, got %v", err)
		}
	})

	t.Run("record donation is atomic and idempotent", func(t *testing.T) {
		s := newStore(t)
		c := charge(s, "c2")
		sig := "sig-a-" + uniq
		d := domain.Donation{Signature: sig, ChargeID: c.ID, StreamerID: "default", DonorName: "Fulano", Message: "oi",
			Amount: domain.Amount{Asset: domain.SOL, Units: 500_000_000}, Slot: 7, CreatedAt: t0.Add(time.Minute)}
		a := alert("a1", sig, t0)
		var wg sync.WaitGroup
		created := make(chan bool, 5)
		for i := 0; i < 5; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				r, err := s.RecordDonation(ctx, d, &a)
				if err != nil {
					t.Error(err)
				}
				created <- r.Created
			}()
		}
		wg.Wait()
		close(created)
		n := 0
		for c := range created {
			if c {
				n++
			}
		}
		if n != 1 {
			t.Fatalf("want exactly one created, got %d", n)
		}
		got, _ := s.GetCharge(ctx, c.ID)
		if got.Status != domain.ChargePaid || got.Signature != sig || got.PaidAt == nil {
			t.Fatalf("charge %+v", got)
		}
		if ok, _ := s.DonationExists(ctx, sig); !ok {
			t.Fatal("donation missing")
		}
		dd, err := s.GetDonation(ctx, sig)
		if err != nil || dd.ChargeID != c.ID || dd.Slot != 7 {
			t.Fatalf("%+v %v", dd, err)
		}
		q, _ := s.AlertsByStatus(ctx, domain.AlertQueued, 0)
		if len(q) != 1 || q[0].ID != a.ID || q[0].Signature != sig {
			t.Fatalf("alerts %+v", q)
		}
	})

	// Finding 4: once paid, a reference is public on the chain; citing it again must not reuse the
	// donor's name and message.
	t.Run("paid charge is not found by reference and cannot be paid twice", func(t *testing.T) {
		s := newStore(t)
		c := charge(s, "c3")
		first := domain.Donation{Signature: "sig-c3-1-" + uniq, ChargeID: c.ID, StreamerID: "default",
			DonorName: "Fulano", Message: "oi", Amount: c.Amount, CreatedAt: t0}
		if r, err := s.RecordDonation(ctx, first, nil); err != nil || !r.Created {
			t.Fatalf("first payment: %+v %v", r, err)
		}
		if _, err := s.ChargeByReference(ctx, []string{c.Reference}); !errors.Is(err, app.ErrNotFound) {
			t.Fatalf("paid charge must not be found by reference, got %v", err)
		}
		second := first
		second.Signature = "sig-c3-2-" + uniq
		a := alert("a3", second.Signature, t0)
		if _, err := s.RecordDonation(ctx, second, &a); !errors.Is(err, app.ErrChargeAlreadyPaid) {
			t.Fatalf("want ErrChargeAlreadyPaid, got %v", err)
		}
		if ok, _ := s.DonationExists(ctx, second.Signature); ok {
			t.Fatal("nothing may be written when the charge was already paid")
		}
		if q, _ := s.AlertsByStatus(ctx, domain.AlertQueued, 0); len(q) != 0 {
			t.Fatalf("no alert expected, got %+v", q)
		}
		got, _ := s.GetCharge(ctx, c.ID)
		if got.Signature != first.Signature {
			t.Fatalf("charge must keep the first signature, got %q", got.Signature)
		}
	})

	// Finding 3: pending charges used to stay in the database forever.
	t.Run("delete expired pending charges", func(t *testing.T) {
		s := newStore(t)
		old := charge(s, "old")   // expires t0+15m
		paid := charge(s, "paid") // expires t0+15m but is paid
		if _, err := s.RecordDonation(ctx, domain.Donation{Signature: "sig-paid-" + uniq, ChargeID: paid.ID,
			StreamerID: "default", Amount: paid.Amount, CreatedAt: t0}, nil); err != nil {
			t.Fatal(err)
		}
		fresh := domain.Charge{ID: "fresh" + uniq, StreamerID: "default", DonorName: "Bia", Message: "",
			Amount: paid.Amount, Reference: "ref-fresh" + uniq, Status: domain.ChargePending,
			CreatedAt: t0.Add(time.Hour), ExpiresAt: t0.Add(time.Hour + 15*time.Minute)}
		if err := s.CreateCharge(ctx, fresh); err != nil {
			t.Fatal(err)
		}
		n, err := s.DeleteExpiredCharges(ctx, t0.Add(30*time.Minute))
		if err != nil || n != 1 {
			t.Fatalf("deleted %d, err %v", n, err)
		}
		if _, err := s.GetCharge(ctx, old.ID); !errors.Is(err, app.ErrNotFound) {
			t.Fatal("expired pending charge should be gone")
		}
		for _, id := range []string{paid.ID, fresh.ID} {
			if _, err := s.GetCharge(ctx, id); err != nil {
				t.Fatalf("%s must stay: %v", id, err)
			}
		}
		if _, err := s.ChargeByReference(ctx, []string{old.Reference}); !errors.Is(err, app.ErrNotFound) {
			t.Fatal("reference of a deleted charge must not be found")
		}
	})

	t.Run("mark charge seen once, only while pending", func(t *testing.T) {
		s := newStore(t)
		c := charge(s, "seen")
		at := t0.Add(time.Minute)
		if ok, err := s.MarkChargeSeen(ctx, c.ID, "sig-seen-1-"+uniq, at); err != nil || !ok {
			t.Fatalf("first mark: %v %v", ok, err)
		}
		if ok, err := s.MarkChargeSeen(ctx, c.ID, "sig-seen-2-"+uniq, at.Add(time.Second)); err != nil || ok {
			t.Fatalf("second mark must not write: %v %v", ok, err)
		}
		got, err := s.GetCharge(ctx, c.ID)
		if err != nil || got.SeenAt == nil || !got.SeenAt.Equal(at) || got.SeenSignature != "sig-seen-1-"+uniq {
			t.Fatalf("seen not stored: %+v %v", got, err)
		}
		if got.Status != domain.ChargePending {
			t.Fatal("being seen does not change the stored status")
		}
		if _, err := s.ChargeByReference(ctx, []string{c.Reference}); err != nil {
			t.Fatalf("a seen charge can still be paid: %v", err)
		}
		paid := charge(s, "seenpaid")
		if _, err := s.RecordDonation(ctx, domain.Donation{Signature: "sig-seenpaid-" + uniq, ChargeID: paid.ID,
			StreamerID: "default", Amount: paid.Amount, CreatedAt: t0}, nil); err != nil {
			t.Fatal(err)
		}
		if ok, err := s.MarkChargeSeen(ctx, paid.ID, "late-"+uniq, at); err != nil || ok {
			t.Fatalf("a paid charge is not marked: %v %v", ok, err)
		}
		anon := domain.Charge{ID: "anon" + uniq, StreamerID: "default", Amount: paid.Amount,
			Reference: "ref-anon" + uniq, Status: domain.ChargePending, CreatedAt: t0, ExpiresAt: t0.Add(15 * time.Minute)}
		if err := s.CreateCharge(ctx, anon); err != nil {
			t.Fatal(err)
		}
		if got, err := s.GetCharge(ctx, anon.ID); err != nil || !got.Anonymous() || got.Message != "" {
			t.Fatalf("anonymous charge round trip: %+v %v", got, err)
		}
	})

	t.Run("below minimum donation without alert", func(t *testing.T) {
		s := newStore(t)
		sig := "sig-b-" + uniq
		r, err := s.RecordDonation(ctx, domain.Donation{Signature: sig, StreamerID: "default", Anonymous: true, BelowMinimum: true,
			Amount: domain.Amount{Asset: domain.USDC, Units: 1}, CreatedAt: t0}, nil)
		if err != nil || !r.Created {
			t.Fatal(err)
		}
		if q, _ := s.AlertsByStatus(ctx, domain.AlertQueued, 0); len(q) != 0 {
			t.Fatal("no alert expected")
		}
	})

	t.Run("alert compare-and-set and order", func(t *testing.T) {
		s := newStore(t)
		a2 := alert("a2", "", t0.Add(2*time.Second))
		a1 := alert("a1", "", t0.Add(time.Second))
		a1.Test, a2.Test = true, true
		for _, a := range []domain.Alert{a2, a1} {
			if err := s.CreateAlert(ctx, a); err != nil {
				t.Fatal(err)
			}
		}
		q, _ := s.AlertsByStatus(ctx, domain.AlertQueued, 0)
		if len(q) != 2 || q[0].ID != a1.ID {
			t.Fatalf("order %+v", q)
		}
		if l, _ := s.AlertsByStatus(ctx, domain.AlertQueued, 1); len(l) != 1 {
			t.Fatal("limit not applied")
		}
		a1.Status = domain.AlertReady
		a1.Audio = &domain.Audio{URL: "u", Mime: "audio/wav", DurationMs: 1234}
		if err := s.UpdateAlert(ctx, a1, domain.AlertQueued); err != nil {
			t.Fatal(err)
		}
		if err := s.UpdateAlert(ctx, a1, domain.AlertQueued); !errors.Is(err, app.ErrConflict) {
			t.Fatalf("want ErrConflict, got %v", err)
		}
		got, _ := s.GetAlert(ctx, a1.ID)
		if got.Status != domain.AlertReady || got.Audio == nil || got.Audio.DurationMs != 1234 || !got.Test {
			t.Fatalf("%+v", got)
		}
		if _, err := s.GetAlert(ctx, "missing"); !errors.Is(err, app.ErrNotFound) {
			t.Fatal("want ErrNotFound")
		}
	})

	t.Run("cursors", func(t *testing.T) {
		s := newStore(t)
		addr := "addr-" + uniq
		if c, _ := s.GetCursor(ctx, addr); c != "" {
			t.Fatal("empty cursor expected")
		}
		_ = s.SetCursor(ctx, addr, "s1")
		_ = s.SetCursor(ctx, addr, "s2")
		if c, _ := s.GetCursor(ctx, addr); c != "s2" {
			t.Fatalf("got %q", c)
		}
	})
}
