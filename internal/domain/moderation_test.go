package domain

import "testing"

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
