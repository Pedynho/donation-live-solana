package domain

import (
	"sync"
	"testing"
)

func TestModeration(t *testing.T) {
	f := NewModerationFilter([]string{"porra", "merda"})
	cases := map[string]string{
		"Que PORRA é essa":       "Que ***** é essa",
		"merda!":                 "*****!",
		"Pôrrá":                  "*****",
		"esporradico não existe": "esporradico não existe", // whole words only
		"tudo certo por aqui":    "tudo certo por aqui",
	}
	for in, want := range cases {
		if got := f.Censor(in); got != want {
			t.Errorf("%q: want %q got %q", in, want, got)
		}
	}
	if !f.HasBlocked("que merda") || f.HasBlocked("oi") {
		t.Fatal("HasBlocked mismatch")
	}
}

// The filter is shared by the HTTP handlers, the transaction handler and the voice worker, so it
// must be safe for concurrent use. A shared transform.Transformer made it panic under load.
func TestCensorIsSafeForConcurrentUse(t *testing.T) {
	f := NewModerationFilter(DefaultBlockedWords)
	var wg sync.WaitGroup
	for g := 0; g < 16; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 300; i++ {
				if got := f.Censor("Ação PORRA é ótima"); got != "Ação ***** é ótima" {
					t.Errorf("got %q", got)
					return
				}
			}
		}()
	}
	wg.Wait()
}
