package base58

import (
	"bytes"
	"testing"
)

func TestRoundTrip(t *testing.T) {
	cases := [][]byte{{}, {0}, {0, 0, 1}, []byte("hello world"), bytes.Repeat([]byte{255}, 32)}
	for _, c := range cases {
		got, err := Decode(Encode(c))
		if err != nil || !bytes.Equal(got, c) {
			t.Fatalf("round trip %v: got %v err %v", c, got, err)
		}
	}
}

func TestKnownVector(t *testing.T) {
	// System program id is 32 zero bytes.
	if got := Encode(make([]byte, 32)); got != "11111111111111111111111111111111" {
		t.Fatalf("got %s", got)
	}
	if !IsPublicKey("EPjFWdd5AufqSSqeM2qN1xzybapC8G4wEGGkZwyTDt1v") {
		t.Fatal("USDC mint should be a valid public key")
	}
	if IsPublicKey("0OIl") {
		t.Fatal("invalid alphabet accepted")
	}
}
