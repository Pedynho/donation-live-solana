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
	empty := validInput()
	empty.DonorName = "   "
	low := validInput()
	low.Amount = Amount{USDC, 1_000_000}
	for name, in := range map[string]NewChargeInput{"name": long, "message": longMsg, "empty": empty, "low": low} {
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
	if c.StatusAt(t0.Add(14*time.Minute)) != ChargePending {
		t.Fatal("still pending")
	}
	if c.StatusAt(t0.Add(16*time.Minute)) != ChargeExpired {
		t.Fatal("should read as expired")
	}
	c.MarkPaid("sig", t0.Add(20*time.Minute))
	if c.StatusAt(t0.Add(30*time.Minute)) != ChargePaid {
		t.Fatal("paid after expiry stays paid")
	}
}
