// Package overlayws is the WebSocket adapter between the backend and the OBS overlay.
// It implements app.OverlaySender and forwards overlay messages to a Listener (the dispatcher).
package overlayws

import (
	"time"

	"github.com/Pedynho/donation-live-solana/internal/domain"
)

// ProtocolVersion is the contract version.
const ProtocolVersion = 1

// AmountMsg is the amount block of alert.play.
type AmountMsg struct {
	Value   string `json:"value"`
	Asset   string `json:"asset"`
	Display string `json:"display"`
}

// AudioMsg is the audio block of alert.play; null only when every voice failed.
type AudioMsg struct {
	URL        string `json:"url"`
	Mime       string `json:"mime"`
	DurationMs int    `json:"durationMs"`
}

// PlayMsg is alert.play. donorName and message are null for an anonymous donation.
type PlayMsg struct {
	Type      string    `json:"type"`
	Version   int       `json:"version"`
	AlertID   string    `json:"alertId"`
	DonorName *string   `json:"donorName"`
	Message   *string   `json:"message"`
	Amount    AmountMsg `json:"amount"`
	Audio     *AudioMsg `json:"audio"`
	Tier      string    `json:"tier"`
	CreatedAt time.Time `json:"createdAt"`
}

// NewPlayMsg converts a domain alert into the wire format.
func NewPlayMsg(a domain.Alert) PlayMsg {
	m := PlayMsg{Type: "alert.play", Version: ProtocolVersion, AlertID: a.ID, Tier: a.Tier,
		CreatedAt: a.CreatedAt.UTC(),
		Amount:    AmountMsg{Value: a.Amount.Value(), Asset: string(a.Amount.Asset), Display: a.Amount.Display()}}
	if m.Tier == "" {
		m.Tier = domain.DefaultTier
	}
	if !a.Anonymous {
		name, msg := a.DonorName, a.Message
		m.DonorName, m.Message = &name, &msg
	}
	if a.Audio != nil {
		m.Audio = &AudioMsg{URL: a.Audio.URL, Mime: a.Audio.Mime, DurationMs: a.Audio.DurationMs}
	}
	return m
}

// SimpleMsg covers alert.skip, ping and pong.
type SimpleMsg struct {
	Type    string `json:"type"`
	Version int    `json:"version"`
	AlertID string `json:"alertId,omitempty"`
}

// InMsg is anything the overlay sends: hello, alert.started, alert.ended, alert.error, pong.
type InMsg struct {
	Type             string `json:"type"`
	Version          int    `json:"version"`
	AlertID          string `json:"alertId"`
	Reason           string `json:"reason"`
	LastEndedAlertID string `json:"lastEndedAlertId"`
	// Token authenticates the overlay in hello when the URL has no ?token= (finding 9).
	Token string `json:"token,omitempty"`
}
