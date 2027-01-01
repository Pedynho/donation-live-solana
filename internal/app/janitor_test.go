package app_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Pedynho/donation-live-solana/internal/app"
	"github.com/Pedynho/donation-live-solana/internal/app/apptest"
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

func TestJanitorDeletesOldAudio(t *testing.T) {
	e := newEnv()
	audio := &apptest.AudioStore{}
	j := &app.Janitor{Store: e.store, Clock: e.clock, Audio: audio, AudioRetention: 7 * 24 * time.Hour}
	j.Sweep(context.Background())
	if want := e.clock.Now().Add(-7 * 24 * time.Hour); !audio.DeletedBefore.Equal(want) {
		t.Fatalf("audio cleanup cut-off %v, want %v", audio.DeletedBefore, want)
	}
}
