package domain

import (
	"strings"
	"testing"
	"time"
)

var t0 = time.Date(2027, 1, 1, 20, 0, 0, 0, time.UTC)

func validInput() NewChargeInput {
	return NewChargeInput{
		ID: "c1", StreamerID: "default", DonorName: "Fulano", Message: "Salve!",
		Amount: Amount{SOL, 500_000_000}, Reference: "ref", Now: t0, TTL: 15 * time.Minute,
	}
}

func TestNewChargeValid(t *testing.T) {
	c, err := NewCharge(validInput(), DefaultMinimums())
	if err != nil {
		t.Fatal(err)
	}
	if c.Status != ChargePending || !c.ExpiresAt.Equal(t0.Add(15*time.Minute)) {
		t.Fatalf("unexpected charge %+v", c)
	}
}

func TestNewChargeValidation(t *testing.T) {
	long := validInput()
	long.DonorName = strings.Repeat("a", 31)
	longMsg := validInput()
	longMsg.Message = strings.Repeat("é", 201)
	low := validInput()
	low.Amount = Amount{USDC, 1_000_000}
	for name, in := range map[string]NewChargeInput{"name": long, "message": longMsg, "low": low} {
		if _, err := NewCharge(in, DefaultMinimums()); err == nil {
			t.Fatalf("%s: expected validation error", name)
		}
	}
	okAccents := validInput()
	okAccents.DonorName = strings.Repeat("ã", 30)
	if _, err := NewCharge(okAccents, DefaultMinimums()); err != nil {
		t.Fatalf("30 runes must pass: %v", err)
	}
}

func TestChargeStatusAt(t *testing.T) {
	c, _ := NewCharge(validInput(), DefaultMinimums())
	if c.StatusAt(t0.Add(14*time.Minute), time.Minute) != ChargePending {
		t.Fatal("still pending")
	}
	if c.StatusAt(t0.Add(16*time.Minute), time.Minute) != ChargeExpired {
		t.Fatal("should read as expired")
	}
	c.MarkPaid("sig", t0.Add(20*time.Minute))
	if c.StatusAt(t0.Add(30*time.Minute), time.Minute) != ChargePaid {
		t.Fatal("paid after expiry stays paid")
	}
}

func TestEmptyOrAnonymousNameOpensAnonymousCharge(t *testing.T) {
	for _, name := range []string{"", "   ", "Anônimo", "anonimo", " ANÔNIMA "} {
		in := validInput()
		in.DonorName = name
		c, err := NewCharge(in, DefaultMinimums())
		if err != nil {
			t.Fatalf("%q: %v", name, err)
		}
		if !c.Anonymous() || c.DonorName != "" || c.Message != "" {
			t.Fatalf("%q: want anonymous charge without name and message, got %+v", name, c)
		}
	}
	named, _ := NewCharge(validInput(), DefaultMinimums())
	if named.Anonymous() {
		t.Fatal("a charge with a name is not anonymous")
	}
	if !IsAnonymousName("Anônimo") || IsAnonymousName("Anônimo da Silva") {
		t.Fatal("only the bare word means anonymous")
	}
}

func TestChargeConfirmingWhileSeenAndNotFinalized(t *testing.T) {
	window := 2 * time.Minute
	c, _ := NewCharge(validInput(), DefaultMinimums())
	if !c.MarkSeen("sig1", t0.Add(time.Minute)) {
		t.Fatal("a pending charge can be marked as seen")
	}
	if c.StatusAt(t0.Add(90*time.Second), window) != ChargeConfirming {
		t.Fatal("seen and not finalized reads as confirming")
	}
	if c.MarkSeen("sig2", t0.Add(2*time.Minute)) || c.SeenSignature != "sig1" {
		t.Fatal("the first signature seen stays")
	}
	if c.StatusAt(t0.Add(4*time.Minute), window) != ChargePending {
		t.Fatal("after the window with no finalized payment it goes back to pending")
	}
	late, _ := NewCharge(validInput(), DefaultMinimums())
	late.MarkSeen("sig3", t0.Add(15*time.Minute))
	if late.StatusAt(t0.Add(16*time.Minute), window) != ChargeConfirming {
		t.Fatal("a payment seen around expiry reads as confirming, not expired")
	}
	if late.StatusAt(t0.Add(18*time.Minute), window) != ChargeExpired {
		t.Fatal("after the window an expired charge reads as expired")
	}
	late.MarkPaid("sig3", t0.Add(16*time.Minute))
	if late.StatusAt(t0.Add(16*time.Minute), window) != ChargePaid || late.MarkSeen("x", t0) {
		t.Fatal("paid wins over confirming, and a paid charge is not marked as seen")
	}
}
