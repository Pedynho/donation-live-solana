package fake

import (
	"context"
	"testing"
)

func TestDurationFollowsText(t *testing.T) {
	v := &Voice{}
	short, _ := v.Synthesize(context.Background(), "oi")
	long, _ := v.Synthesize(context.Background(), string(make([]rune, 100)))
	if short.DurationMs != 1500 || long.DurationMs != 6000 || short.Mime != "audio/wav" {
		t.Fatalf("short %d long %d", short.DurationMs, long.DurationMs)
	}
	v.Fail = true
	if _, err := v.Synthesize(context.Background(), "x"); err == nil {
		t.Fatal("want failure")
	}
}
