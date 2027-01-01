package app

import (
	"context"
	"log/slog"
	"time"
)

// Janitor deletes data that is no longer needed: pending charges that expired more than
// ChargeRetention ago (finding 3 of docs/security-review-2027-01.md). A payment that arrives after
// that still counts, as an anonymous donation.
type Janitor struct {
	Store           Store
	Clock           Clock
	ChargeRetention time.Duration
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
