package domain

import (
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

// Field limits from the plan.
const (
	MaxDonorNameRunes = 30
	MaxMessageRunes   = 200
)

// ChargeStatus is the lifecycle of a charge: pending → paid or expired (and paid after expired).
// confirming is read-only: a transaction citing the reference was seen but is not finalized yet.
type ChargeStatus string

const (
	ChargePending    ChargeStatus = "pending"
	ChargeConfirming ChargeStatus = "confirming"
	ChargePaid       ChargeStatus = "paid"
	ChargeExpired    ChargeStatus = "expired"
)

// ValidationError explains which field is wrong.
type ValidationError struct{ Field, Reason string }

func (e *ValidationError) Error() string { return e.Field + ": " + e.Reason }

// IsValidation reports whether err is a ValidationError.
func IsValidation(err error) bool {
	var v *ValidationError
	return errors.As(err, &v)
}

// Charge is a donation request with a unique Solana Pay reference.
type Charge struct {
	ID         string
	StreamerID string
	DonorName  string
	Message    string
	Amount     Amount
	Reference  string
	Status     ChargeStatus
	CreatedAt  time.Time
	ExpiresAt  time.Time
	PaidAt     *time.Time
	Signature  string
	// SeenAt and SeenSignature record the first confirmed (not yet finalized) transaction that
	// cited the reference. They only feed the confirming status; the donation still waits for
	// the finalized transaction.
	SeenAt        *time.Time
	SeenSignature string
}

// Anonymous reports whether the donor chose not to give a name. An anonymous charge carries no
// name and no message, so its alert is the anonymous card (donorName and message null).
func (c Charge) Anonymous() bool { return c.DonorName == "" }

var anonymousNames = map[string]bool{"anônimo": true, "anonimo": true, "anônima": true, "anonima": true}

// IsAnonymousName reports whether the donor typed only the word "anônimo" (older donation pages
// sent it as the name of an anonymous donation).
func IsAnonymousName(name string) bool {
	return anonymousNames[strings.ToLower(strings.TrimSpace(name))]
}

// NewChargeInput carries what is needed to open a charge.
type NewChargeInput struct {
	ID, StreamerID, DonorName, Message, Reference string
	Amount                                        Amount
	Now                                           time.Time
	TTL                                           time.Duration
}

// NewCharge validates the donor's data and opens a pending charge.
// Moderation is applied by the caller, which owns the word list.
func NewCharge(in NewChargeInput, min Minimums) (Charge, error) {
	name := strings.TrimSpace(in.DonorName)
	msg := strings.TrimSpace(in.Message)
	if name == "" || IsAnonymousName(name) {
		name, msg = "", "" // anonymous: no name and no message (docs/overlay-contract.md)
	}
	switch {
	case utf8.RuneCountInString(name) > MaxDonorNameRunes:
		return Charge{}, &ValidationError{"donorName", fmt.Sprintf("até %d caracteres", MaxDonorNameRunes)}
	case utf8.RuneCountInString(msg) > MaxMessageRunes:
		return Charge{}, &ValidationError{"message", fmt.Sprintf("até %d caracteres", MaxMessageRunes)}
	case !in.Amount.Asset.Valid():
		return Charge{}, &ValidationError{"asset", "use SOL ou USDC"}
	case !min.Allows(in.Amount):
		return Charge{}, &ValidationError{"amount", "mínimo de " + min.Of(in.Amount.Asset).Display()}
	case in.Amount.Units > MaxAmount(in.Amount.Asset).Units:
		return Charge{}, &ValidationError{"amount", "máximo de " + MaxAmount(in.Amount.Asset).Display()}
	}
	return Charge{
		ID: in.ID, StreamerID: in.StreamerID, DonorName: name, Message: msg,
		Amount: in.Amount, Reference: in.Reference, Status: ChargePending,
		CreatedAt: in.Now, ExpiresAt: in.Now.Add(in.TTL),
	}, nil
}

// StatusAt returns the status as seen at now. A pending charge whose payment was seen less than
// confirmWindow ago reads as confirming (even past its expiry, since late payments count); after
// that window, or with nothing seen, a pending charge past its expiry reads as expired.
func (c Charge) StatusAt(now time.Time, confirmWindow time.Duration) ChargeStatus {
	if c.Status != ChargePending {
		return c.Status
	}
	if c.SeenAt != nil && now.Before(c.SeenAt.Add(confirmWindow)) {
		return ChargeConfirming
	}
	if now.After(c.ExpiresAt) {
		return ChargeExpired
	}
	return ChargePending
}

// MarkSeen records the first confirmed transaction that cited the reference. It returns false,
// changing nothing, when the charge is paid or a transaction was already seen.
func (c *Charge) MarkSeen(signature string, at time.Time) bool {
	if c.Status != ChargePending || c.SeenAt != nil {
		return false
	}
	c.SeenAt, c.SeenSignature = &at, signature
	return true
}

// MarkPaid records the payment. A charge is accepted even after it expired (decision 10).
func (c *Charge) MarkPaid(signature string, at time.Time) {
	c.Status = ChargePaid
	c.Signature = signature
	c.PaidAt = &at
}
