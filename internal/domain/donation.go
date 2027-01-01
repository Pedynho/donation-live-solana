package domain

import "time"

// Donation is money that reached the wallet in a finalized transaction.
// The transaction signature is its unique key.
type Donation struct {
	Signature    string
	ChargeID     string // empty when the payment had no known reference
	StreamerID   string
	DonorName    string
	Message      string
	Amount       Amount
	Anonymous    bool
	BelowMinimum bool
	Slot         uint64
	BlockTime    *time.Time
	CreatedAt    time.Time
}

// AnonymousName is what the overlay shows for a payment without a reference.
const AnonymousName = "Anônimo"
