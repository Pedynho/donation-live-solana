package app

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/Pedynho/donation-live-solana/internal/domain"
)

// AlertPreparer reads the outbox (queued alerts), moderates again, synthesizes the voice and marks
// the alert ready. Voices are tried in order (Google, then Piper); if all fail the alert goes without audio.
type AlertPreparer struct {
	Store   Store
	Voices  []SpeechSynthesizer
	Audio   AudioStore
	Filter  *domain.ModerationFilter
	Clock   Clock
	OnReady func()
	Wake    *Signal
	Log     *slog.Logger
}

func (p *AlertPreparer) log() *slog.Logger {
	if p.Log != nil {
		return p.Log
	}
	return slog.Default()
}

// PrepareQueued handles every queued alert and returns how many became ready.
func (p *AlertPreparer) PrepareQueued(ctx context.Context) (int, error) {
	alerts, err := p.Store.AlertsByStatus(ctx, domain.AlertQueued, 50)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, a := range alerts {
		ok, err := p.prepare(ctx, a)
		if err != nil {
			p.log().Error("prepare alert", "alert", a.ID, "err", err)
			continue
		}
		if ok {
			n++
		}
	}
	if n > 0 && p.OnReady != nil {
		p.OnReady()
	}
	return n, nil
}

func (p *AlertPreparer) prepare(ctx context.Context, a domain.Alert) (bool, error) {
	a.DonorName = p.Filter.Censor(a.DonorName)
	a.Message = p.Filter.Censor(a.Message)
	text := a.SpokenText()
	for _, v := range p.Voices {
		sp, err := v.Synthesize(ctx, text)
		if err != nil {
			p.log().Warn("voice failed, trying next", "voice", v.Name(), "alert", a.ID, "err", err)
			continue
		}
		url, err := p.Audio.Save(ctx, a.ID+extFor(sp.Mime), sp.Data, sp.Mime)
		if err != nil {
			p.log().Warn("audio store failed", "alert", a.ID, "err", err)
			continue
		}
		a.Audio = &domain.Audio{URL: url, Mime: sp.Mime, DurationMs: sp.DurationMs}
		break
	}
	if a.Audio == nil {
		p.log().Error("all voices failed, alert goes without audio", "alert", a.ID)
	}
	if err := a.Transition(domain.AlertReady); err != nil {
		return false, err
	}
	a.UpdatedAt = p.Clock.Now()
	if err := p.Store.UpdateAlert(ctx, a, domain.AlertQueued); err != nil {
		if errors.Is(err, ErrConflict) {
			return false, nil // skipped meanwhile
		}
		return false, err
	}
	return true, nil
}

func extFor(mime string) string {
	switch strings.ToLower(mime) {
	case "audio/mpeg":
		return ".mp3"
	case "audio/ogg":
		return ".ogg"
	default:
		return ".wav"
	}
}

// Run prepares alerts whenever woken, and every interval as a safety net.
func (p *AlertPreparer) Run(ctx context.Context, interval time.Duration) {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		if _, err := p.PrepareQueued(ctx); err != nil && ctx.Err() == nil {
			p.log().Error("prepare queued", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-p.Wake.C():
		}
	}
}
