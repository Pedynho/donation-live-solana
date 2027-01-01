package app_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Pedynho/donation-live-solana/internal/app"
)

func TestJanitorDeletesChargesPastRetention(t *testing.T) {
	e := newEnv()
	ctx := context.Background()
	v, err := e.charges.Create(ctx, app.CreateChargeInput{DonorName: "Ana", Asset: "SOL", Amount: "1"})
	if err != nil {
		t.Fatal(err)
	}
	j := &app.Janitor{Store: e.store, Clock: e.clock, ChargeRetention: 7 * 24 * time.Hour}
	e.clock.Advance(6 * 24 * time.Hour)
	j.Sweep(ctx)
	if _, err := e.store.GetCharge(ctx, v.Charge.ID); err != nil {
		t.Fatalf("charge deleted too early: %v", err)
	}
	e.clock.Advance(2 * 24 * time.Hour)
	j.Sweep(ctx)
	if _, err := e.store.GetCharge(ctx, v.Charge.ID); !errors.Is(err, app.ErrNotFound) {
		t.Fatalf("charge past retention should be gone, got %v", err)
	}
}
