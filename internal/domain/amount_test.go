package domain

import (
	"testing"
	"time"
)

func TestParseAmount(t *testing.T) {
	cases := []struct {
		asset Asset
		in    string
		units int64
		ok    bool
	}{
		{SOL, "0.5", 500_000_000, true},
		{SOL, "0,1", 100_000_000, true},
		{SOL, "1", 1_000_000_000, true},
		{USDC, "5", 5_000_000, true},
		{USDC, "5.25", 5_250_000, true},
		{USDC, "5.1234567", 0, false}, // more decimals than the token has
		{SOL, "-1", 0, false},
		{SOL, "0", 0, false},
		{SOL, "abc", 0, false},
		{Asset("BTC"), "1", 0, false},
	}
	for _, c := range cases {
		got, err := ParseAmount(c.asset, c.in)
		if c.ok != (err == nil) {
			t.Fatalf("%s %q: err=%v", c.asset, c.in, err)
		}
		if c.ok && got.Units != c.units {
			t.Fatalf("%s %q: want %d got %d", c.asset, c.in, c.units, got.Units)
		}
	}
}

func TestAmountFormatting(t *testing.T) {
	cases := []struct {
		a       Amount
		value   string
		display string
	}{
		{Amount{SOL, 500_000_000}, "0.5", "0,5 SOL"},
		{Amount{SOL, 1_000_000_000}, "1", "1 SOL"},
		{Amount{USDC, 5_000_000}, "5", "5 USDC"},
		{Amount{USDC, 12_340_000}, "12.34", "12,34 USDC"},
		{Amount{SOL, 1}, "0.000000001", "0,000000001 SOL"},
	}
	for _, c := range cases {
		if got := c.a.Value(); got != c.value {
			t.Errorf("value: want %s got %s", c.value, got)
		}
		if got := c.a.Display(); got != c.display {
			t.Errorf("display: want %s got %s", c.display, got)
		}
	}
}

func TestMinimums(t *testing.T) {
	m := DefaultMinimums()
	if m.Allows(Amount{SOL, 99_999_999}) {
		t.Fatal("below 0.1 SOL must not pass")
	}
	if !m.Allows(Amount{SOL, 100_000_000}) {
		t.Fatal("0.1 SOL must pass")
	}
	if m.Allows(Amount{USDC, 4_999_999}) || !m.Allows(Amount{USDC, 5_000_000}) {
		t.Fatal("USDC minimum is 5")
	}
}

// Finding 10 of docs/security-review-2027-01.md: w*10^dec overflowed int64, so 18446744074 SOL
// became a charge of about 0.29 SOL.
func TestParseAmountRejectsOverflow(t *testing.T) {
	for _, in := range []string{"18446744074", "9223372037", "9223372036.854775808", "99999999999999999999"} {
		if a, err := ParseAmount(SOL, in); err == nil {
			t.Errorf("%s SOL accepted as %d lamports", in, a.Units)
		}
	}
	if a, err := ParseAmount(SOL, "9223372036.854775807"); err != nil || a.Units != 9223372036854775807 {
		t.Fatalf("largest int64 amount: %v %v", a, err)
	}
}

func TestChargeHasMaximum(t *testing.T) {
	now := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	in := NewChargeInput{ID: "c", DonorName: "Ana", Reference: "r", Now: now, TTL: time.Minute}
	in.Amount, _ = ParseAmount(USDC, "1000000.000001")
	if _, err := NewCharge(in, DefaultMinimums()); !IsValidation(err) {
		t.Fatalf("above the maximum must fail validation, got %v", err)
	}
	in.Amount, _ = ParseAmount(USDC, "1000000")
	if _, err := NewCharge(in, DefaultMinimums()); err != nil {
		t.Fatalf("maximum itself must pass: %v", err)
	}
}
