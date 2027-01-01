package app

import (
	"context"
	"strings"

	"github.com/Pedynho/donation-live-solana/internal/domain"
)

// AdminService backs the streamer panel: test alerts and skipping.
type AdminService struct {
	Store         Store
	IDs           IDGenerator
	Clock         Clock
	Settings      Settings
	Filter        *domain.ModerationFilter
	Dispatcher    *Dispatcher
	OnAlertQueued func()
}

// TestAlertInput: every field is optional.
type TestAlertInput struct {
	DonorName, Message, Asset, Amount string
}

// CreateTestAlert queues a fake alert that goes through voice and queue like a real one.
// Nothing is paid and no donation is recorded.
func (s *AdminService) CreateTestAlert(ctx context.Context, in TestAlertInput) (domain.Alert, error) {
	if strings.TrimSpace(in.DonorName) == "" {
		in.DonorName = "Teste"
	}
	if strings.TrimSpace(in.Message) == "" && in.Message == "" {
		in.Message = "Este é um alerta de teste."
	}
	if in.Asset == "" {
		in.Asset = "SOL"
	}
	if in.Amount == "" {
		in.Amount = "0.5"
	}
	asset := domain.Asset(strings.ToUpper(in.Asset))
	amount, err := domain.ParseAmount(asset, in.Amount)
	if err != nil {
		return domain.Alert{}, &domain.ValidationError{Field: "amount", Reason: err.Error()}
	}
	// Same limits as a real charge.
	if _, err := domain.NewCharge(domain.NewChargeInput{DonorName: in.DonorName, Message: in.Message,
		Amount: amount}, domain.Minimums{asset: 0}); err != nil {
		return domain.Alert{}, err
	}
	now := s.Clock.Now()
	a := domain.Alert{
		ID: s.IDs.NewID(), StreamerID: s.Settings.StreamerID,
		DonorName: s.Filter.Censor(strings.TrimSpace(in.DonorName)), Message: s.Filter.Censor(strings.TrimSpace(in.Message)),
		Amount: amount, Test: true, Tier: domain.DefaultTier, Status: domain.AlertQueued,
		CreatedAt: now, UpdatedAt: now,
	}
	if err := s.Store.CreateAlert(ctx, a); err != nil {
		return domain.Alert{}, err
	}
	if s.OnAlertQueued != nil {
		s.OnAlertQueued()
	}
	return a, nil
}

// Skip skips an alert (playing or still queued).
func (s *AdminService) Skip(ctx context.Context, id string) error { return s.Dispatcher.Skip(ctx, id) }
