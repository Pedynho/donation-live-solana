package app

import (
	"context"
	"fmt"
	"log/slog"
	"net/url"
	"strings"
	"sync"
	"time"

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
	// Chain, when set, lets Get look for a confirmed (not yet finalized) payment so the donation
	// page can show "confirming". Lookups are throttled by ConfirmCheckInterval and
	// ConfirmChecksPerSecond; nil turns them off.
	Chain ChainReader
	// OnSeen receives the signature of a payment seen at confirmed, so it is processed as soon as
	// it is finalized instead of waiting for the reconciler. It must not block.
	OnSeen func(signature string)
	Log    *slog.Logger

	throttle confirmThrottle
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
	return ChargeView{Charge: c, Status: c.StatusAt(now, s.Settings.FinalityTimeout), SolanaPayURL: SolanaPayURL(c, s.Settings)}, nil
}

// Get returns a charge with its current status.
func (s *ChargeService) Get(ctx context.Context, id string) (ChargeView, error) {
	c, err := s.Store.GetCharge(ctx, id)
	if err != nil {
		return ChargeView{}, err
	}
	now := s.Clock.Now()
	if c.Status == domain.ChargePending && c.SeenAt == nil {
		s.lookForPayment(ctx, &c, now)
	}
	return ChargeView{Charge: c, Status: c.StatusAt(now, s.Settings.FinalityTimeout), SolanaPayURL: SolanaPayURL(c, s.Settings)}, nil
}

// confirmLookupTimeout bounds the chain lookup made inside a status request.
const confirmLookupTimeout = 2 * time.Second

// lookForPayment asks the chain, at commitment confirmed, whether a transaction already cites the
// charge's reference. Errors only leave the status as it was: the finalized path is what counts.
func (s *ChargeService) lookForPayment(ctx context.Context, c *domain.Charge, now time.Time) {
	if s.Chain == nil || !s.throttle.allow(c.ID, now, s.Settings.ConfirmCheckInterval, s.Settings.ConfirmChecksPerSecond) {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, confirmLookupTimeout)
	defer cancel()
	sigs, err := s.Chain.ConfirmedSignatures(ctx, c.Reference, 5)
	if err != nil {
		s.log().Warn("confirming lookup failed", "charge", c.ID, "err", err)
		return
	}
	for _, sig := range sigs {
		if sig.Failed {
			continue
		}
		if _, err := s.Store.MarkChargeSeen(ctx, c.ID, sig.Signature, now); err != nil {
			s.log().Warn("mark charge seen", "charge", c.ID, "err", err)
			return
		}
		c.MarkSeen(sig.Signature, now)
		if s.OnSeen != nil {
			s.OnSeen(sig.Signature)
		}
		return
	}
}

func (s *ChargeService) log() *slog.Logger {
	if s.Log != nil {
		return s.Log
	}
	return slog.Default()
}

// confirmThrottle allows one lookup per charge per interval and at most perSecond lookups in each
// second for the whole service, so polling donation pages cannot flood the RPC provider.
type confirmThrottle struct {
	mu     sync.Mutex
	last   map[string]time.Time
	second time.Time
	used   int
}

func (t *confirmThrottle) allow(id string, now time.Time, interval time.Duration, perSecond int) bool {
	if perSecond <= 0 {
		return false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.last == nil {
		t.last = map[string]time.Time{}
	}
	if last, ok := t.last[id]; ok && now.Sub(last) < interval {
		return false
	}
	if sec := now.Truncate(time.Second); !sec.Equal(t.second) {
		t.second, t.used = sec, 0
	}
	if t.used >= perSecond {
		return false
	}
	t.used++
	t.last[id] = now
	if len(t.last) > 10_000 { // forget charges nobody is polling any more
		for k, v := range t.last {
			if now.Sub(v) > time.Minute {
				delete(t.last, k)
			}
		}
	}
	return true
}

// SolanaPayURL builds a Solana Pay transfer request. The donor's message never goes in the link or memo.
func SolanaPayURL(c domain.Charge, st Settings) string {
	q := []string{"amount=" + c.Amount.Value()}
	if c.Amount.Asset == domain.USDC {
		q = append(q, "spl-token="+st.USDCMint)
	}
	q = append(q, "reference="+c.Reference)
	if st.LiveLabel != "" {
		// Solana Pay wallets read the label as URI-encoded text: a space is %20, never "+".
		q = append(q, "label="+strings.ReplaceAll(url.QueryEscape(st.LiveLabel), "+", "%20"))
	}
	return "solana:" + st.WalletAddress + "?" + strings.Join(q, "&")
}
