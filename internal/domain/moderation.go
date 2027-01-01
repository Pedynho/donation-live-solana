package domain

import (
	"strings"
	"unicode"

	"golang.org/x/text/runes"
	"golang.org/x/text/transform"
	"golang.org/x/text/unicode/norm"
)

// ModerationFilter censors blocked words, whole words only, ignoring case and accents.
type ModerationFilter struct {
	blocked map[string]struct{}
}

// NewModerationFilter builds a filter from a word list.
func NewModerationFilter(words []string) *ModerationFilter {
	f := &ModerationFilter{blocked: map[string]struct{}{}}
	for _, w := range words {
		if w = fold(strings.TrimSpace(w)); w != "" {
			f.blocked[w] = struct{}{}
		}
	}
	return f
}

// DefaultBlockedWords is a short starter list; the real list belongs in configuration.
var DefaultBlockedWords = []string{
	"porra", "caralho", "merda", "puta", "foda", "fdp", "cacete", "viado", "buceta", "arrombado",
}

// stripMarks builds a new transformer on every call: transformers keep state and a shared one
// panics when two goroutines use it at the same time.
func stripMarks() transform.Transformer {
	return transform.Chain(norm.NFD, runes.Remove(runes.In(unicode.Mn)), norm.NFC)
}

func fold(s string) string {
	out, _, err := transform.String(stripMarks(), strings.ToLower(s))
	if err != nil {
		return strings.ToLower(s)
	}
	return out
}

func isWordRune(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }

// Censor replaces each blocked word with asterisks of the same length.
func (f *ModerationFilter) Censor(text string) string {
	if f == nil || len(f.blocked) == 0 {
		return text
	}
	rs := []rune(text)
	var b strings.Builder
	for i := 0; i < len(rs); {
		if !isWordRune(rs[i]) {
			b.WriteRune(rs[i])
			i++
			continue
		}
		j := i
		for j < len(rs) && isWordRune(rs[j]) {
			j++
		}
		word := string(rs[i:j])
		if _, bad := f.blocked[fold(word)]; bad {
			b.WriteString(strings.Repeat("*", j-i))
		} else {
			b.WriteString(word)
		}
		i = j
	}
	return b.String()
}

// HasBlocked reports whether the text contains a blocked word.
func (f *ModerationFilter) HasBlocked(text string) bool { return f.Censor(text) != text }
