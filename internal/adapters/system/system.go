// Package system has the real Clock, IDGenerator and ReferenceGenerator.
package system

import (
	"crypto/ed25519"
	"crypto/rand"
	"time"

	"github.com/Pedynho/donation-live-solana/internal/platform/base58"
	"github.com/Pedynho/donation-live-solana/internal/platform/ulid"
)

// Clock is the wall clock.
type Clock struct{}

func (Clock) Now() time.Time { return time.Now().UTC() }

// IDs makes ULIDs.
type IDs struct{}

func (IDs) NewID() string { return ulid.New(time.Now()) }

// References makes a fresh ed25519 key pair and keeps only the public key;
// the private key is dropped right away, as the plan says.
type References struct{}

func (References) NewReference() (string, error) {
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return "", err
	}
	return base58.Encode(pub), nil
}
