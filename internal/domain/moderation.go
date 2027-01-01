package domain

import (
	"regexp"
	"strings"
	"unicode"

	"golang.org/x/text/runes"
	"golang.org/x/text/transform"
	"golang.org/x/text/unicode/norm"
)

// ModerationFilter censors blocked words and removes contacts (links, @handles, e-mails and
// phone numbers) from the donor's name and message before they go on screen and to the voice.
//
// Matching ignores case and accents and sees through the usual tricks: full-width letters
// (NFKC), invisible characters, separators between letters ("p.o.r.r.a", "p o r r a"), digits
// used as letters ("p0rr4") and repeated letters ("porraaa").
type ModerationFilter struct {
	blocked map[string]struct{}
	deduped map[string]struct{} // blocked words with repeated letters collapsed
}

// NewModerationFilter builds a filter from a word list.
func NewModerationFilter(words []string) *ModerationFilter {
	f := &ModerationFilter{blocked: map[string]struct{}{}, deduped: map[string]struct{}{}}
	for _, w := range words {
		if k := key(strings.TrimSpace(w)); k != "" {
			f.blocked[k] = struct{}{}
			f.deduped[dedupe(k)] = struct{}{}
		}
	}
	return f
}

// DefaultBlockedWords is a short starter list; the real list belongs in configuration.
var DefaultBlockedWords = []string{
	"porra", "caralho", "merda", "puta", "foda", "fdp", "cacete", "viado", "buceta", "arrombado",
}

// CleanText normalizes text typed by a donor: NFKC (full-width and compatibility characters
// become plain ones), no invisible format characters (zero-width spaces, bidi overrides, soft
// hyphens, BOM) and no control characters except line breaks. A zero-width joiner survives only
// between two non-letters, so emoji sequences stay whole.
func CleanText(s string) string {
	s = norm.NFKC.String(s)
	s = strings.ReplaceAll(s, "\r\n", "\n")
	rs := []rune(s)
	var b strings.Builder
	for i, r := range rs {
		switch {
		case r == '\n':
			b.WriteRune(r)
		case r == '\t' || r == '\r':
			b.WriteRune(' ')
		case r == '\u200d':
			if i > 0 && i < len(rs)-1 && !isLetterOrDigit(rs[i-1]) && !isLetterOrDigit(rs[i+1]) {
				b.WriteRune(r)
			}
		case unicode.Is(unicode.Cf, r), unicode.IsControl(r):
		default:
			b.WriteRune(r)
		}
	}
	return strings.TrimSpace(b.String())
}

func isLetterOrDigit(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }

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

// leet maps characters commonly typed in place of letters.
var leet = map[rune]rune{'0': 'o', '1': 'i', '3': 'e', '4': 'a', '5': 's', '7': 't', '@': 'a', '$': 's'}

// key is the comparable form of a piece of text: folded letters and digits, leet replaced,
// everything else (separators, punctuation) dropped.
func key(s string) string {
	var b strings.Builder
	for _, r := range fold(s) {
		if m, ok := leet[r]; ok {
			b.WriteRune(m)
		} else if isLetterOrDigit(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// dedupe collapses runs of the same letter ("porraaa" and "porra" both become "pora").
func dedupe(s string) string {
	var b strings.Builder
	var last rune
	for i, r := range s {
		if i == 0 || r != last {
			b.WriteRune(r)
		}
		last = r
	}
	return b.String()
}

func (f *ModerationFilter) isBlocked(k string) bool {
	if len(k) < 2 {
		return false
	}
	if _, ok := f.blocked[k]; ok {
		return true
	}
	_, ok := f.deduped[dedupe(k)]
	return ok
}

// Contacts are replaced by contactMask, even when no word is blocked.
const contactMask = "***"

var tld = `(?:com|net|org|io|gg|tv|me|br|xyz|app|dev|live|link|site|online|store|shop|info|co|ly|to|sh|fun|club|bet|vip|pro|biz|ru|cn)`

var contactPatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)\b(?:https?://|www\.)\S+`),
	regexp.MustCompile(`(?i)[\p{L}\p{N}._%+-]+@[\p{L}\p{N}.-]+\.[\p{L}]{2,}`),
	regexp.MustCompile(`(?i)\b[\p{L}\p{N}-]+(?:\.[\p{L}\p{N}-]+)*\.` + tld + `\b(?:\.[a-z]{2})?(?:/\S*)?`),
	regexp.MustCompile(`(?:^|[^\p{L}\p{N}_.@])(@[\p{L}\p{N}_.]{2,})`),
	regexp.MustCompile(`\+?\(?\d(?:[\s().-]*\d){7,}`),
}

func removeContacts(s string) string {
	for i, re := range contactPatterns {
		if i == 3 { // @handle: keep the character before the @
			s = re.ReplaceAllStringFunc(s, func(m string) string {
				at := strings.IndexRune(m, '@')
				return m[:at] + contactMask
			})
			continue
		}
		s = re.ReplaceAllString(s, contactMask)
	}
	return s
}

func isWordRune(r rune) bool { return isLetterOrDigit(r) || r == '@' || r == '$' }

// Censor cleans the text, removes contacts and replaces each blocked word (in any of the
// disguises listed on ModerationFilter) with asterisks of the same length.
func (f *ModerationFilter) Censor(text string) string {
	if f == nil {
		return text
	}
	text = removeContacts(CleanText(text))
	if len(f.blocked) == 0 {
		return text
	}
	rs := []rune(text)
	mark := make([]bool, len(rs))
	markSpan := func(from, to int) { // word runes and the separators between them
		for i := from; i < to; i++ {
			mark[i] = true
		}
	}

	// 1. Plain words, with leet: "porra", "p0rr4", "p@rra".
	for i := 0; i < len(rs); {
		if !isWordRune(rs[i]) {
			i++
			continue
		}
		j := i
		for j < len(rs) && isWordRune(rs[j]) {
			j++
		}
		if f.isBlocked(key(string(rs[i:j]))) {
			markSpan(i, j)
		}
		i = j
	}

	// 2. Chunks between spaces with separators inside: "p.o.r.r.a", "f-d-p".
	type chunk struct{ from, to, letters int }
	var chunks []chunk
	for i := 0; i < len(rs); {
		if unicode.IsSpace(rs[i]) {
			i++
			continue
		}
		j := i
		for j < len(rs) && !unicode.IsSpace(rs[j]) {
			j++
		}
		first, last, n := -1, -1, 0
		for k := i; k < j; k++ {
			if isWordRune(rs[k]) {
				if first < 0 {
					first = k
				}
				last, n = k, n+1
			}
		}
		if first >= 0 {
			chunks = append(chunks, chunk{first, last + 1, n})
			if f.isBlocked(key(string(rs[first : last+1]))) {
				markSpan(first, last+1)
			}
		}
		i = j
	}

	// 3. Single letters separated by spaces: "p o r r a".
	for i := 0; i < len(chunks); i++ {
		if chunks[i].letters != 1 {
			continue
		}
		j := i
		for j < len(chunks) && chunks[j].letters == 1 {
			j++
		}
		for a := i; a < j; a++ {
			var k strings.Builder
			for b := a; b < j; b++ {
				k.WriteString(key(string(rs[chunks[b].from:chunks[b].to])))
				if b > a && f.isBlocked(k.String()) {
					for c := a; c <= b; c++ {
						markSpan(chunks[c].from, chunks[c].to)
					}
				}
			}
		}
		i = j
	}

	for i := range rs {
		if mark[i] {
			rs[i] = '*'
		}
	}
	return string(rs)
}

// HasBlocked reports whether the text contains a blocked word or a contact.
func (f *ModerationFilter) HasBlocked(text string) bool {
	return f.Censor(text) != CleanText(text)
}
