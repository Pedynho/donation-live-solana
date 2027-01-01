package app

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/Pedynho/donation-live-solana/internal/domain"
)

// Dispatcher sends one alert at a time to the overlay and waits for alert.ended, or for
// max(durationMs, MinCardMs) + Grace counted from alert.started (or from sending, if started never comes).
// The queue lives in the store, so it survives restarts and a disconnected overlay.
type Dispatcher struct {
	Store    Store
	Sender   OverlaySender
	Clock    Clock
	Settings Settings
	Log      *slog.Logger

	events chan overlayEvent
	wake   *Signal
	// lastEnded is the alertId the overlay said it already finished (hello.lastEndedAlertId).
	lastEnded string
}

type eventKind int

const (
	evConnected eventKind = iota
	evDisconnected
	evStarted
	evEnded
	evError
	evSkip
)

type overlayEvent struct {
	kind    eventKind
	alertID string
	reason  string
	reply   chan error
}

// ErrNotSkippable is returned when the alert already finished.
var ErrNotSkippable = errors.New("alert already finished")

// NewDispatcher wires a dispatcher.
func NewDispatcher(store Store, sender OverlaySender, clock Clock, st Settings, log *slog.Logger) *Dispatcher {
	if log == nil {
		log = slog.Default()
	}
	return &Dispatcher{Store: store, Sender: sender, Clock: clock, Settings: st, Log: log,
		events: make(chan overlayEvent, 64), wake: NewSignal()}
}

// Wake tells the dispatcher a new alert may be ready.
func (d *Dispatcher) Wake() { d.wake.Notify() }

func (d *Dispatcher) push(ev overlayEvent) { d.events <- ev }

// OverlayConnected is called on hello; lastEnded may be empty.
func (d *Dispatcher) OverlayConnected(lastEnded string) {
	d.push(overlayEvent{kind: evConnected, alertID: lastEnded})
}

// OverlayDisconnected is called when an overlay page goes away.
func (d *Dispatcher) OverlayDisconnected() { d.push(overlayEvent{kind: evDisconnected}) }

// AlertStarted is called on alert.started.
func (d *Dispatcher) AlertStarted(id string) { d.push(overlayEvent{kind: evStarted, alertID: id}) }

// AlertEnded is called on alert.ended.
func (d *Dispatcher) AlertEnded(id string) { d.push(overlayEvent{kind: evEnded, alertID: id}) }

// AlertError is called on alert.error. It is informational: the dispatcher keeps waiting for
// alert.ended or the timeout (contract point 1).
func (d *Dispatcher) AlertError(id, reason string) {
	d.push(overlayEvent{kind: evError, alertID: id, reason: reason})
}

// Skip stops the alert if it is playing, or removes it from the queue.
func (d *Dispatcher) Skip(ctx context.Context, id string) error {
	reply := make(chan error, 1)
	select {
	case d.events <- overlayEvent{kind: evSkip, alertID: id, reply: reply}:
	case <-ctx.Done():
		return ctx.Err()
	}
	select {
	case err := <-reply:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Run is the dispatch loop.
func (d *Dispatcher) Run(ctx context.Context) {
	for ctx.Err() == nil {
		if !d.Sender.Connected() {
			d.idle(ctx, nil)
			continue
		}
		cur, err := d.next(ctx)
		if err != nil {
			d.Log.Error("dispatcher: load next", "err", err)
			d.sleep(ctx, time.Second)
			continue
		}
		if cur == nil {
			d.idle(ctx, d.wake.C())
			continue
		}
		if cur.Status == domain.AlertPlaying && cur.ID == d.lastEnded {
			// The overlay reloaded after finishing this alert; do not play it again.
			d.finish(ctx, *cur, domain.AlertPlayed, "overlay already ended it")
			continue
		}
		d.play(ctx, *cur)
	}
}

func (d *Dispatcher) next(ctx context.Context) (*domain.Alert, error) {
	playing, err := d.Store.AlertsByStatus(ctx, domain.AlertPlaying, 1)
	if err != nil {
		return nil, err
	}
	if len(playing) > 0 {
		return &playing[0], nil
	}
	ready, err := d.Store.AlertsByStatus(ctx, domain.AlertReady, 1)
	if err != nil {
		return nil, err
	}
	if len(ready) == 0 {
		return nil, nil
	}
	a := ready[0]
	if err := a.Transition(domain.AlertPlaying); err != nil {
		return nil, err
	}
	a.UpdatedAt = d.Clock.Now()
	if err := d.Store.UpdateAlert(ctx, a, domain.AlertReady); err != nil {
		if errors.Is(err, ErrConflict) {
			return d.next(ctx)
		}
		return nil, err
	}
	return &a, nil
}

// cardTimeout is max(durationMs, MinCardMs) + Grace (contract point 3).
func (d *Dispatcher) cardTimeout(a domain.Alert) time.Duration {
	ms := d.Settings.MinCardMs
	if a.Audio != nil && a.Audio.DurationMs > ms {
		ms = a.Audio.DurationMs
	}
	return time.Duration(ms)*time.Millisecond + d.Settings.Grace
}

func (d *Dispatcher) play(ctx context.Context, a domain.Alert) {
	if err := d.Sender.SendPlay(ctx, a); err != nil {
		d.Log.Warn("dispatcher: send play failed", "alert", a.ID, "err", err)
		d.sleep(ctx, 500*time.Millisecond)
		return
	}
	d.Log.Info("alert.play sent", "alert", a.ID)
	timer := time.NewTimer(d.cardTimeout(a))
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			d.finish(ctx, a, domain.AlertPlayed, "timeout without alert.ended")
			return
		case ev := <-d.events:
			switch ev.kind {
			case evStarted:
				if ev.alertID == a.ID {
					timer.Reset(d.cardTimeout(a))
				}
			case evEnded:
				if ev.alertID == a.ID {
					d.finish(ctx, a, domain.AlertPlayed, "alert.ended")
					return
				}
			case evError:
				if ev.alertID == a.ID {
					d.Log.Warn("overlay reported alert.error", "alert", a.ID, "reason", ev.reason)
				}
			case evDisconnected:
				if !d.Sender.Connected() {
					return // stays "playing"; resent on reconnect
				}
			case evConnected:
				d.lastEnded = ev.alertID
				if ev.alertID == a.ID {
					d.finish(ctx, a, domain.AlertPlayed, "overlay already ended it")
					return
				}
				// A page (re)connected mid-alert: send the same alert again; the overlay ignores ids it already played.
				_ = d.Sender.SendPlay(ctx, a)
			case evSkip:
				if ev.alertID == a.ID {
					_ = d.Sender.SendSkip(ctx, a.ID)
					d.finish(ctx, a, domain.AlertSkipped, "skipped by streamer")
					ev.reply <- nil
					return
				}
				ev.reply <- d.skipQueued(ctx, ev.alertID)
			}
		}
	}
}

// idle waits for an event or a wake-up while nothing is playing.
func (d *Dispatcher) idle(ctx context.Context, wake <-chan struct{}) {
	select {
	case <-ctx.Done():
	case <-wake:
	case ev := <-d.events:
		switch ev.kind {
		case evConnected:
			d.lastEnded = ev.alertID
		case evSkip:
			ev.reply <- d.skipQueued(ctx, ev.alertID)
		}
	}
}

func (d *Dispatcher) skipQueued(ctx context.Context, id string) error {
	for attempt := 0; attempt < 3; attempt++ {
		a, err := d.Store.GetAlert(ctx, id)
		if err != nil {
			return err
		}
		from := a.Status
		if err := a.Transition(domain.AlertSkipped); err != nil {
			return ErrNotSkippable
		}
		a.UpdatedAt = d.Clock.Now()
		err = d.Store.UpdateAlert(ctx, a, from)
		if !errors.Is(err, ErrConflict) {
			return err
		}
	}
	return ErrConflict
}

func (d *Dispatcher) finish(ctx context.Context, a domain.Alert, to domain.AlertStatus, why string) {
	from := a.Status
	if err := a.Transition(to); err != nil {
		d.Log.Error("dispatcher: transition", "err", err)
		return
	}
	a.UpdatedAt = d.Clock.Now()
	if err := d.Store.UpdateAlert(ctx, a, from); err != nil {
		d.Log.Error("dispatcher: save", "alert", a.ID, "err", err)
		return
	}
	d.Log.Info("alert finished", "alert", a.ID, "status", to, "why", why)
}

func (d *Dispatcher) sleep(ctx context.Context, dur time.Duration) {
	select {
	case <-ctx.Done():
	case <-time.After(dur):
	}
}
