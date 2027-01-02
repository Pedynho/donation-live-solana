// Package app holds the use cases and the ports (interfaces) that adapters implement.
package app

import (
	"context"
	"errors"
	"time"

	"github.com/Pedynho/donation-live-solana/internal/domain"
)

// ErrNotFinalized means the transaction exists but is not finalized yet (or not visible yet).
var ErrNotFinalized = errors.New("transaction not finalized yet")

// ErrNotFound is returned by stores for missing records.
var ErrNotFound = errors.New("not found")

// ErrChargeAlreadyPaid is returned by RecordDonation when the donation cites a charge that another
// transaction already paid. Nothing is written; the caller records the money as anonymous.
var ErrChargeAlreadyPaid = errors.New("charge already paid")

// ErrConflict is returned when a compare-and-set update finds another status.
var ErrConflict = errors.New("conflict: status changed")

// SignatureInfo is one entry of getSignaturesForAddress.
type SignatureInfo struct {
	Signature string
	Slot      uint64
	Failed    bool
}

// TokenDelta is the change of one SPL token account inside a transaction.
type TokenDelta struct {
	Account string
	Owner   string
	Mint    string
	Delta   int64
}

// ChainTransaction is the vendor-neutral view of a finalized transaction.
type ChainTransaction struct {
	Signature   string
	Slot        uint64
	BlockTime   *time.Time
	Failed      bool
	AccountKeys []string
	Signers     []string         // accounts that signed the transaction
	SOLDeltas   map[string]int64 // lamport change per account
	TokenDeltas []TokenDelta
}

// ChainReader reads the Solana chain (Helius, another RPC, or the sandbox mock).
type ChainReader interface {
	// FinalizedTransaction returns ErrNotFinalized while the transaction is not finalized.
	FinalizedTransaction(ctx context.Context, signature string) (*ChainTransaction, error)
	// RecentSignatures lists up to limit finalized signatures older than before (if set) and newer
	// than until (if set), newest first.
	RecentSignatures(ctx context.Context, address, before, until string, limit int) ([]SignatureInfo, error)
	// ConfirmedSignatures lists up to limit signatures citing address at commitment confirmed
	// (finalized or not yet), newest first. Used only to show a charge as confirming.
	ConfirmedSignatures(ctx context.Context, address string, limit int) ([]SignatureInfo, error)
}

// RecordDonationResult tells whether the donation was new.
type RecordDonationResult struct{ Created bool }

// Store is the persistence port. RecordDonation must be atomic and idempotent by signature:
// it writes the donation, marks the charge paid and writes the alert (outbox) in one transaction.
// If the charge was already paid by another signature it writes nothing and returns ErrChargeAlreadyPaid.
type Store interface {
	CreateCharge(ctx context.Context, c domain.Charge) error
	GetCharge(ctx context.Context, id string) (domain.Charge, error)
	// DeleteExpiredCharges removes pending charges that expired before the given time.
	DeleteExpiredCharges(ctx context.Context, expiredBefore time.Time) (int, error)
	// MarkChargeSeen records the first confirmed transaction citing the charge's reference, only
	// while the charge is pending and nothing was seen yet. It reports whether it wrote.
	MarkChargeSeen(ctx context.Context, id, signature string, at time.Time) (bool, error)
	// ChargeByReference finds a charge that is not paid yet among the references.
	ChargeByReference(ctx context.Context, references []string) (domain.Charge, error)

	RecordDonation(ctx context.Context, d domain.Donation, alert *domain.Alert) (RecordDonationResult, error)
	DonationExists(ctx context.Context, signature string) (bool, error)
	GetDonation(ctx context.Context, signature string) (domain.Donation, error)

	CreateAlert(ctx context.Context, a domain.Alert) error
	GetAlert(ctx context.Context, id string) (domain.Alert, error)
	// UpdateAlert saves a only if the stored status is still from (compare-and-set); else ErrConflict.
	UpdateAlert(ctx context.Context, a domain.Alert, from domain.AlertStatus) error
	// AlertsByStatus returns alerts in creation order.
	AlertsByStatus(ctx context.Context, status domain.AlertStatus, limit int) ([]domain.Alert, error)

	GetCursor(ctx context.Context, address string) (string, error)
	SetCursor(ctx context.Context, address, signature string) error
}

// Speech is synthesized audio.
type Speech struct {
	Data       []byte
	Mime       string
	DurationMs int
}

// SpeechSynthesizer turns pt-BR text into audio.
type SpeechSynthesizer interface {
	Name() string
	Synthesize(ctx context.Context, text string) (Speech, error)
}

// AudioStore keeps audio files and returns their public URL.
type AudioStore interface {
	Save(ctx context.Context, name string, data []byte, mime string) (string, error)
	// DeleteOlderThan removes files saved before t.
	DeleteOlderThan(ctx context.Context, t time.Time) (int, error)
}

// OverlaySender delivers messages to the connected overlay pages.
type OverlaySender interface {
	Connected() bool
	SendPlay(ctx context.Context, a domain.Alert) error
	SendSkip(ctx context.Context, alertID string) error
}

// Clock lets tests control time.
type Clock interface{ Now() time.Time }

// IDGenerator makes unique ids.
type IDGenerator interface{ NewID() string }

// ReferenceGenerator makes a fresh Solana Pay reference (a public key; the private key is discarded).
type ReferenceGenerator interface{ NewReference() (string, error) }
