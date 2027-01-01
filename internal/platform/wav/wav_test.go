package wav

import "testing"

func TestToneDuration(t *testing.T) {
	for _, ms := range []int{500, 1500, 4200} {
		got, err := DurationMs(Tone(ms, 16000))
		if err != nil {
			t.Fatal(err)
		}
		if got != ms {
			t.Fatalf("want %d ms, got %d", ms, got)
		}
	}
}

func TestRejectsGarbage(t *testing.T) {
	if _, err := DurationMs([]byte("not audio")); err == nil {
		t.Fatal("expected error")
	}
}
