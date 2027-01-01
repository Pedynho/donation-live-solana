package app

import (
	"context"
	"log/slog"
	"time"
)

// Janitor deletes data that is no longer needed: pending charges that expired more than
// ChargeRetention ago (finding 3 of docs/security-review-2027-01.md; a payment that arrives after
// that still counts, as an anonymous donation) and alert audio older than AudioRetention
// (finding 13: the audio is the donor's message read aloud).
type Janitor struct {
	Store           Store
	Clock           Clock
	ChargeRetention time.Duration
	Audio           AudioStore
	AudioRetention  time.Duration
	Log             *slog.Logger
}

func (j *Janitor) log() *slog.Logger {
	if j.Log != nil {
		return j.Log
	}
	return slog.Default()
}

// Sweep runs one cleanup round.
func (j *Janitor) Sweep(ctx context.Context) {
	now := j.Clock.Now()
	if j.ChargeRetention > 0 {
		n, err := j.Store.DeleteExpiredCharges(ctx, now.Add(-j.ChargeRetention))
		if err != nil {
			j.log().Warn("delete expired charges", "err", err)
		} else if n > 0 {
			j.log().Info("expired charges deleted", "count", n)
		}
	}
	if j.Audio != nil && j.AudioRetention > 0 {
		n, err := j.Audio.DeleteOlderThan(ctx, now.Add(-j.AudioRetention))
		if err != nil {
			j.log().Warn("delete old audio", "err", err)
		} else if n > 0 {
			j.log().Info("old audio deleted", "count", n)
		}
	}
}

// Run sweeps every interval until ctx ends.
func (j *Janitor) Run(ctx context.Context, interval time.Duration) {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		j.Sweep(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
