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

// Finding 6 of docs/security-review-2027-01.md: tricks that used to get past the filter.
func TestModerationResistsEvasion(t *testing.T) {
	f := NewModerationFilter(DefaultBlockedWords)
	cases := map[string]string{
		"que p.o.r.r.a":           "que *********",
		"que p-o-r-r-a boa":       "que ********* boa",
		"que p o r r a":           "que * * * * *",
		"p0rr4 de live":           "***** de live",
		"f.d.p":                   "*****",
		"PoRRaaaa":                "********",
		"put@ que pariu":          "**** que pariu",
		"ｐｏｒｒａ":                   "*****",       // full width, folded by NFKC
		"po\u200brra":             "*****",       // zero width space removed first
		"po\u00adrra total":       "***** total", // soft hyphen
		"tudo certo por aqui":     "tudo certo por aqui",
		"esporradico não existe":  "esporradico não existe",
		"doei 1000 reais, valeu!": "doei 1000 reais, valeu!",
	}
	for in, want := range cases {
		if got := f.Censor(in); got != want {
			t.Errorf("%q: want %q got %q", in, want, got)
		}
	}
}

func TestModerationRemovesContacts(t *testing.T) {
	f := NewModerationFilter(DefaultBlockedWords)
	cases := map[string]string{
		"acessa https://golpe.example/x agora": "acessa *** agora",
		"entra em www.golpe.com":               "entra em ***",
		"entra em golpe.com.br/promo":          "entra em ***",
		"chama no t.me/golpista":               "chama no ***",
		"segue meu insta @fulano_123":          "segue meu insta ***",
		"manda email pra fulano@exemplo.com":   "manda email pra ***",
		"me chama 11 98765-4321":               "me chama ***",
		"zap +55 (11) 98765 4321 valeu":        "zap *** valeu",
		"Salve, manda um abraço!":              "Salve, manda um abraço!",
		"vale 0.5 SOL e 10 USDC":               "vale 0.5 SOL e 10 USDC",
	}
	for in, want := range cases {
		if got := f.Censor(in); got != want {
			t.Errorf("%q: want %q got %q", in, want, got)
		}
	}
}

func TestCleanText(t *testing.T) {
	cases := map[string]string{
		"oi\u202etudo":       "oitudo",             // bidi override
		"o\u200di":           "oi",                 // joiner between letters
		"\ufeffoi":           "oi",                 // BOM
		"a\tb\r\nc\x00":      "a b\nc",             // controls
		"ｆｕｌａｎｏ":             "fulano",             // full width
		"👨\u200d👩\u200d👧 oi": "👨\u200d👩\u200d👧 oi", // emoji joiner kept
		"  Ação  ":           "Ação",
	}
	for in, want := range cases {
		if got := CleanText(in); got != want {
			t.Errorf("%q: want %q got %q", in, want, got)
		}
	}
}
