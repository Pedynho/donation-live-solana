package domain

import (
	"fmt"
	"time"
)

// AlertStatus: queued → ready → playing → played, or skipped when the streamer skips it.
type AlertStatus string

const (
	AlertQueued  AlertStatus = "queued"
	AlertReady   AlertStatus = "ready"
	AlertPlaying AlertStatus = "playing"
	AlertPlayed  AlertStatus = "played"
	AlertSkipped AlertStatus = "skipped"
)

// Audio is the synthesized speech for an alert.
type Audio struct {
	URL        string
	Mime       string
	DurationMs int
}

// Alert is what the overlay shows and speaks.
type Alert struct {
	ID         string
	StreamerID string
	Signature  string // donation signature; empty for test alerts
	DonorName  string
	Message    string
	Amount     Amount
	Anonymous  bool
	Test       bool
	Tier       string
	Status     AlertStatus
	Audio      *Audio
	CreatedAt  time.Time
	UpdatedAt  time.Time
}

// DefaultTier is used until Afonso names the value tiers.
const DefaultTier = "default"

var allowed = map[AlertStatus][]AlertStatus{
	AlertQueued:  {AlertReady, AlertSkipped},
	AlertReady:   {AlertPlaying, AlertSkipped},
	AlertPlaying: {AlertPlayed, AlertSkipped},
}

// Transition moves the alert to next if the state machine allows it.
func (a *Alert) Transition(next AlertStatus) error {
	for _, s := range allowed[a.Status] {
		if s == next {
			a.Status = next
			return nil
		}
	}
	return fmt.Errorf("alert %s: cannot go from %s to %s", a.ID, a.Status, next)
}

// SpokenText is the sentence sent to the voice engine.
func (a Alert) SpokenText() string {
	if a.Anonymous {
		return "Doação anônima de " + a.Amount.Display()
	}
	s := a.DonorName + " doou " + a.Amount.Display()
	if a.Message != "" {
		s += ": " + a.Message
	}
	return s
}
