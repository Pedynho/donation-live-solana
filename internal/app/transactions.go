package app

import (
	"context"
	"errors"
	"log/slog"

	"github.com/Pedynho/donation-live-solana/internal/domain"
)

// TransactionHandler turns a finalized transaction into at most one donation and one alert.
// Both the listener and the reconciler go through it.
type TransactionHandler struct {
	Store    Store
	Chain    ChainReader
	IDs      IDGenerator
	Clock    Clock
	Settings Settings
	Filter   *domain.ModerationFilter
	// OnAlertQueued is called after a new alert is written (wakes the preparer).
	OnAlertQueued func()
	Log           *slog.Logger
}

// Outcome describes what Handle did, for logs and tests.
type Outcome string

const (
	OutcomeDuplicate    Outcome = "duplicate"
	OutcomeFailedTx     Outcome = "failed_tx"
	OutcomeNotDonation  Outcome = "not_a_donation"
	OutcomeAlert        Outcome = "alert_queued"
	OutcomeBelowMinimum Outcome = "below_minimum"
	OutcomeOwnTx        Outcome = "signed_by_wallet"
)

func (h *TransactionHandler) log() *slog.Logger {
	if h.Log != nil {
		return h.Log
	}
	return slog.Default()
}

// Handle processes one signature. It returns ErrNotFinalized when the caller should retry.
func (h *TransactionHandler) Handle(ctx context.Context, signature string) (Outcome, error) {
	if ok, err := h.Store.DonationExists(ctx, signature); err != nil {
		return "", err
	} else if ok {
		return OutcomeDuplicate, nil
	}
	tx, err := h.Chain.FinalizedTransaction(ctx, signature)
	if err != nil {
		return "", err
	}
	if tx.Failed {
		return OutcomeFailedTx, nil
	}
	// A transaction the wallet itself signed (a swap, closing a token account, unstaking) can add
	// SOL to it, but it is the streamer moving their own money, not a donation (finding 8).
	for _, s := range tx.Signers {
		if s == h.Settings.WalletAddress {
			return OutcomeOwnTx, nil
		}
	}
	credits := h.credits(tx)
	if len(credits) == 0 {
		return OutcomeNotDonation, nil
	}

	charge, err := h.Store.ChargeByReference(ctx, tx.AccountKeys)
	haveCharge := err == nil
	if err != nil && !errors.Is(err, ErrNotFound) {
		return "", err
	}

	d := domain.Donation{
		Signature: tx.Signature, StreamerID: h.Settings.StreamerID,
		Slot: tx.Slot, BlockTime: tx.BlockTime, CreatedAt: h.Clock.Now(),
	}
	if haveCharge {
		if amt, ok := credits[charge.Amount.Asset]; ok {
			d.ChargeID, d.DonorName, d.Message, d.Amount = charge.ID, charge.DonorName, charge.Message, amt
			d.Anonymous = charge.Anonymous() // the donor left the name empty: anonymous card
		} else {
			// Paid in another token than the charge asked: not accepted as the charge (BDD scenario);
			// the money arrived, so it is kept as an anonymous donation.
			h.log().Warn("payment asset differs from charge", "signature", signature, "charge", charge.ID)
			haveCharge = false
		}
	}
	if !haveCharge {
		d.Anonymous = true
		d.Amount = pickCredit(credits)
	}
	d.BelowMinimum = !h.Settings.Minimums.Allows(d.Amount)

	res, err := h.Store.RecordDonation(ctx, d, h.alertFor(d))
	if errors.Is(err, ErrChargeAlreadyPaid) {
		// Another transaction paid this charge first (the reference is public once paid): keep the
		// money as an anonymous donation so nobody can replay the donor's name and message.
		h.log().Warn("charge already paid, recording as anonymous", "signature", signature, "charge", d.ChargeID)
		d.ChargeID, d.DonorName, d.Message, d.Anonymous = "", "", "", true
		res, err = h.Store.RecordDonation(ctx, d, h.alertFor(d))
	}
	if err != nil {
		return "", err
	}
	if !res.Created {
		return OutcomeDuplicate, nil
	}
	h.log().Info("donation recorded", "signature", signature, "amount", d.Amount.Display(),
		"anonymous", d.Anonymous, "below_minimum", d.BelowMinimum, "charge", d.ChargeID)
	if d.BelowMinimum {
		return OutcomeBelowMinimum, nil
	}
	if h.OnAlertQueued != nil {
		h.OnAlertQueued()
	}
	return OutcomeAlert, nil
}

// alertFor builds the queued alert for a donation, or nil when it is below the minimum.
func (h *TransactionHandler) alertFor(d domain.Donation) *domain.Alert {
	if d.BelowMinimum {
		return nil
	}
	now := h.Clock.Now()
	return &domain.Alert{
		ID: h.IDs.NewID(), StreamerID: d.StreamerID, Signature: d.Signature,
		DonorName: h.Filter.Censor(d.DonorName), Message: h.Filter.Censor(d.Message),
		Amount: d.Amount, Anonymous: d.Anonymous, Tier: domain.DefaultTier,
		Status: domain.AlertQueued, CreatedAt: now, UpdatedAt: now,
	}
}

// credits returns what the transaction added to the wallet, per asset. The amount comes from the
// balance change, not from the link, because the donor can change the value in the wallet.
func (h *TransactionHandler) credits(tx *ChainTransaction) map[domain.Asset]domain.Amount {
	out := map[domain.Asset]domain.Amount{}
	if v := tx.SOLDeltas[h.Settings.WalletAddress]; v > 0 {
		out[domain.SOL] = domain.Amount{Asset: domain.SOL, Units: v}
	}
	var usdc int64
	for _, t := range tx.TokenDeltas {
		if t.Mint != h.Settings.USDCMint {
			continue
		}
		if t.Owner == h.Settings.WalletAddress || (h.Settings.USDCTokenAccount != "" && t.Account == h.Settings.USDCTokenAccount) {
			usdc += t.Delta
		}
	}
	if usdc > 0 {
		out[domain.USDC] = domain.Amount{Asset: domain.USDC, Units: usdc}
	}
	return out
}

func pickCredit(c map[domain.Asset]domain.Amount) domain.Amount {
	if a, ok := c[domain.USDC]; ok {
		return a
	}
	return c[domain.SOL]
}
