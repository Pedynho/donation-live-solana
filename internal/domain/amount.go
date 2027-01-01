// Package domain holds the business rules for crypto donations: charges,
// donations, alerts, amounts, minimums and moderation. It imports no
// network, database or vendor package.
package domain

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
)

// Asset is a currency accepted by the service.
type Asset string

const (
	SOL  Asset = "SOL"
	USDC Asset = "USDC"
)

// Decimals returns how many base-unit decimals the asset has.
func (a Asset) Decimals() (int, bool) {
	switch a {
	case SOL:
		return 9, true // lamports
	case USDC:
		return 6, true
	}
	return 0, false
}

// Valid reports whether the asset is accepted.
func (a Asset) Valid() bool { _, ok := a.Decimals(); return ok }

// ErrInvalidAmount is returned for unparsable, zero or negative amounts.
var ErrInvalidAmount = errors.New("invalid amount")

// ErrUnsupportedAsset is returned for assets other than SOL and USDC.
var ErrUnsupportedAsset = errors.New("unsupported asset")

// Amount is a quantity of an asset in base units (lamports for SOL).
type Amount struct {
	Asset Asset
	Units int64
}

// ParseAmount reads a decimal string ("0.5" or "0,5") into base units.
func ParseAmount(asset Asset, s string) (Amount, error) {
	dec, ok := asset.Decimals()
	if !ok {
		return Amount{}, ErrUnsupportedAsset
	}
	s = strings.ReplaceAll(strings.TrimSpace(s), ",", ".")
	if s == "" || strings.HasPrefix(s, "-") || strings.HasPrefix(s, "+") {
		return Amount{}, ErrInvalidAmount
	}
	whole, frac, _ := strings.Cut(s, ".")
	if len(frac) > dec {
		return Amount{}, fmt.Errorf("%w: %s has at most %d decimals", ErrInvalidAmount, asset, dec)
	}
	if whole == "" {
		whole = "0"
	}
	frac += strings.Repeat("0", dec-len(frac))
	w, err := strconv.ParseInt(whole, 10, 64)
	if err != nil {
		return Amount{}, ErrInvalidAmount
	}
	f, err := strconv.ParseInt(frac, 10, 64)
	if err != nil {
		return Amount{}, ErrInvalidAmount
	}
	if w > (math.MaxInt64-f)/pow10(dec) { // w*10^dec+f would overflow int64
		return Amount{}, fmt.Errorf("%w: too large", ErrInvalidAmount)
	}
	units := w*pow10(dec) + f
	if units <= 0 {
		return Amount{}, ErrInvalidAmount
	}
	return Amount{Asset: asset, Units: units}, nil
}

func pow10(n int) int64 {
	p := int64(1)
	for i := 0; i < n; i++ {
		p *= 10
	}
	return p
}

// Value is the decimal string with a dot, as used in the overlay contract ("0.5").
func (a Amount) Value() string {
	dec, _ := a.Asset.Decimals()
	p := pow10(dec)
	whole := a.Units / p
	frac := a.Units % p
	if frac == 0 {
		return strconv.FormatInt(whole, 10)
	}
	fs := fmt.Sprintf("%0*d", dec, frac)
	return strconv.FormatInt(whole, 10) + "." + strings.TrimRight(fs, "0")
}

// Display is the pt-BR text shown and spoken ("0,5 SOL").
func (a Amount) Display() string {
	return strings.Replace(a.Value(), ".", ",", 1) + " " + string(a.Asset)
}

// MaxDonationWhole is the largest charge accepted, in whole units of the asset (finding 10).
const MaxDonationWhole = 1_000_000

// MaxAmount is the largest charge for the asset.
func MaxAmount(asset Asset) Amount {
	dec, _ := asset.Decimals()
	return Amount{Asset: asset, Units: MaxDonationWhole * pow10(dec)}
}

// Minimums holds the smallest amount per asset that produces an alert.
type Minimums map[Asset]int64

// DefaultMinimums are the values Afonso chose: 5 USDC or 0.1 SOL.
func DefaultMinimums() Minimums {
	return Minimums{SOL: 100_000_000, USDC: 5_000_000}
}

// Allows reports whether the amount reaches the minimum for its asset.
func (m Minimums) Allows(a Amount) bool {
	min, ok := m[a.Asset]
	return ok && a.Units >= min
}

// Of returns the minimum for the asset as an Amount.
func (m Minimums) Of(asset Asset) Amount { return Amount{Asset: asset, Units: m[asset]} }
