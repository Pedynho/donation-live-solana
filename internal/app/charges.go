package app

import (
	"context"
	"fmt"
	"net/url"
	"strings"

	"github.com/Pedynho/donation-live-solana/internal/domain"
)

// ChargeService opens charges with a Solana Pay link.
type ChargeService struct {
	Store    Store
	IDs      IDGenerator
	Refs     ReferenceGenerator
	Clock    Clock
	Settings Settings
	Filter   *domain.ModerationFilter
}

// CreateChargeInput is what the donation page sends.
type CreateChargeInput struct {
	DonorName string
	Message   string
	Asset     string
	Amount    string
}

// ChargeView is a charge plus its payment link.
type ChargeView struct {
	Charge       domain.Charge
	Status       domain.ChargeStatus
	SolanaPayURL string
}

// Create validates, moderates and stores a pending charge.
func (s *ChargeService) Create(ctx context.Context, in CreateChargeInput) (ChargeView, error) {
	asset := domain.Asset(strings.ToUpper(strings.TrimSpace(in.Asset)))
	amount, err := domain.ParseAmount(asset, in.Amount)
	if err != nil {
		field := "amount"
		if !asset.Valid() {
			field = "asset"
		}
		return ChargeView{}, &domain.ValidationError{Field: field, Reason: err.Error()}
	}
	ref, err := s.Refs.NewReference()
	if err != nil {
		return ChargeView{}, fmt.Errorf("reference: %w", err)
	}
	now := s.Clock.Now()
	c, err := domain.NewCharge(domain.NewChargeInput{
		ID: s.IDs.NewID(), StreamerID: s.Settings.StreamerID,
		DonorName: s.Filter.Censor(in.DonorName), Message: s.Filter.Censor(in.Message),
		Amount: amount, Reference: ref, Now: now, TTL: s.Settings.ChargeTTL,
	}, s.Settings.Minimums)
	if err != nil {
		return ChargeView{}, err
	}
	if err := s.Store.CreateCharge(ctx, c); err != nil {
		return ChargeView{}, err
	}
	return ChargeView{Charge: c, Status: c.StatusAt(now), SolanaPayURL: SolanaPayURL(c, s.Settings)}, nil
}

// Get returns a charge with its current status.
func (s *ChargeService) Get(ctx context.Context, id string) (ChargeView, error) {
	c, err := s.Store.GetCharge(ctx, id)
	if err != nil {
		return ChargeView{}, err
	}
	return ChargeView{Charge: c, Status: c.StatusAt(s.Clock.Now()), SolanaPayURL: SolanaPayURL(c, s.Settings)}, nil
}

// SolanaPayURL builds a Solana Pay transfer request. The donor's message never goes in the link or memo.
func SolanaPayURL(c domain.Charge, st Settings) string {
	q := []string{"amount=" + c.Amount.Value()}
	if c.Amount.Asset == domain.USDC {
		q = append(q, "spl-token="+st.USDCMint)
	}
	q = append(q, "reference="+c.Reference)
	if st.LiveLabel != "" {
		q = append(q, "label="+url.QueryEscape(st.LiveLabel))
	}
	return "solana:" + st.WalletAddress + "?" + strings.Join(q, "&")
}
