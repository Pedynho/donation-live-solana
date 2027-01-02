package app

import (
	"time"

	"github.com/Pedynho/donation-live-solana/internal/domain"
)

// Settings are the business settings the use cases need.
type Settings struct {
	StreamerID       string
	LiveLabel        string
	WalletAddress    string // receives SOL
	USDCMint         string
	USDCTokenAccount string // wallet's USDC account (receives USDC)
	ChargeTTL        time.Duration
	Minimums         domain.Minimums
	// FinalityTimeout is how long to retry a signature that is not finalized yet.
	FinalityTimeout time.Duration
	FinalityRetry   time.Duration
	// MinCardMs is the minimum time the overlay keeps a card on screen (contract point 3).
	MinCardMs int
	// ChargeRetention is how long an expired pending charge is kept before the janitor deletes it.
	ChargeRetention time.Duration
	// AudioRetention is how long alert audio files are kept.
	AudioRetention time.Duration
	// ConfirmCheckInterval is the shortest gap between two chain lookups for the same charge when
	// the donation page asks for its status (confirming state).
	ConfirmCheckInterval time.Duration
	// ConfirmChecksPerSecond caps those lookups for the whole service; 0 turns them off.
	ConfirmChecksPerSecond int
	// Grace is added to the card time before the dispatcher gives up waiting for alert.ended.
	Grace time.Duration
}

// DefaultSettings fills in the plan's values.
func DefaultSettings() Settings {
	return Settings{
		StreamerID:             "default",
		LiveLabel:              "Live",
		ChargeTTL:              15 * time.Minute,
		Minimums:               domain.DefaultMinimums(),
		FinalityTimeout:        2 * time.Minute,
		FinalityRetry:          2 * time.Second,
		MinCardMs:              6000,
		Grace:                  5 * time.Second,
		ConfirmCheckInterval:   3 * time.Second,
		ConfirmChecksPerSecond: 5,
		ChargeRetention:        7 * 24 * time.Hour,
		AudioRetention:         7 * 24 * time.Hour,
		USDCMint:               "EPjFWdd5AufqSSqeM2qN1xzybapC8G4wEGGkZwyTDt1v",
	}
}
