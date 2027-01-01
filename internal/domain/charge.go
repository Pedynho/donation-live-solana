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
type ChargeStatus string

const (
	ChargePending ChargeStatus = "pending"
	ChargePaid    ChargeStatus = "paid"
	ChargeExpired ChargeStatus = "expired"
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
	switch {
	case name == "":
		return Charge{}, &ValidationError{"donorName", "obrigatório"}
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

// StatusAt returns the status as seen at now: a pending charge past its expiry reads as expired.
func (c Charge) StatusAt(now time.Time) ChargeStatus {
	if c.Status == ChargePending && now.After(c.ExpiresAt) {
		return ChargeExpired
	}
	return c.Status
}

// MarkPaid records the payment. A charge is accepted even after it expired (decision 10).
func (c *Charge) MarkPaid(signature string, at time.Time) {
	c.Status = ChargePaid
	c.Signature = signature
	c.PaidAt = &at
}
