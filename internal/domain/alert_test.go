package domain

import "testing"

func TestSpokenText(t *testing.T) {
	a := Alert{DonorName: "Fulano", Message: "Salve!", Amount: Amount{SOL, 500_000_000}}
	if got := a.SpokenText(); got != "Fulano doou 0,5 SOL: Salve!" {
		t.Fatalf("got %q", got)
	}
	a.Message = ""
	if got := a.SpokenText(); got != "Fulano doou 0,5 SOL" {
		t.Fatalf("got %q", got)
	}
	anon := Alert{Anonymous: true, DonorName: AnonymousName, Amount: Amount{USDC, 5_000_000}}
	if got := anon.SpokenText(); got != "Doação anônima de 5 USDC" {
		t.Fatalf("got %q", got)
	}
}

func TestAlertTransitions(t *testing.T) {
	a := Alert{Status: AlertQueued}
	if err := a.Transition(AlertPlayed); err == nil {
		t.Fatal("queued cannot jump to played")
	}
	for _, s := range []AlertStatus{AlertReady, AlertPlaying, AlertPlayed} {
		if err := a.Transition(s); err != nil {
			t.Fatalf("to %s: %v", s, err)
		}
	}
	b := Alert{Status: AlertReady}
	if err := b.Transition(AlertSkipped); err != nil {
		t.Fatal(err)
	}
	if err := b.Transition(AlertPlaying); err == nil {
		t.Fatal("skipped is final")
	}
}
