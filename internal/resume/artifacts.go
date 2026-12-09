package resume

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// Fixes and checks for two habits of the model's rewrite: it writes a
// concept with the capital it has in the skills section in the middle of a
// sentence ("81 Testes unitários"), and it sometimes stops a sentence
// halfway ("o CI/CD sobe um cluster kind", the rest of the fact gone).

// conceptForms are the spellings of a concept skill (one with a label) as
// the skills section capitalizes them, each with its mid-sentence form.
func (t *tailor) conceptForms() [][2]string {
	var out [][2]string
	for _, s := range t.p.Skills {
		if s.LabelPT == "" && s.LabelEN == "" {
			continue
		}
		for _, n := range []string{s.LabelPT, s.LabelEN, s.Name} {
			if n == "" {
				continue
			}
			c := capFirst(n)
			if low := lowerItem(c); low != c {
				out = append(out, [2]string{c, low})
			}
		}
	}
	return out
}

// midCase writes in lower case a concept that starts with a capital in the
// middle of a sentence: "81 Testes unitários" becomes "81 testes
// unitários". A concept that opens the text or follows a full stop keeps
// its capital, and so do names and acronyms (lowerItem).
func (t *tailor) midCase(text string) string {
	for _, f := range t.conceptForms() {
		var b strings.Builder
		rest := text
		pos := 0
		for {
			i := strings.Index(rest, f[0])
			if i < 0 {
				b.WriteString(rest)
				break
			}
			at := pos + i
			end := i + len(f[0])
			before, _ := utf8.DecodeLastRuneInString(text[:at])
			after, _ := utf8.DecodeRuneInString(rest[end:])
			word := (at == 0 || !isWordRune(before)) && (end == len(rest) || !isWordRune(after))
			b.WriteString(rest[:i])
			if word && at > 0 && !sentenceStart(text[:at]) {
				b.WriteString(f[1])
			} else {
				b.WriteString(f[0])
			}
			rest = rest[end:]
			pos = at + len(f[0])
		}
		text = b.String()
	}
	return text
}

func isWordRune(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }

// sentenceStart reports whether what comes next opens a sentence.
func sentenceStart(before string) bool {
	s := strings.TrimRightFunc(before, unicode.IsSpace)
	if s == "" {
		return true
	}
	r, _ := utf8.DecodeLastRuneInString(s)
	return r == '.' || r == '!' || r == '?'
}

// danglers are words a finished sentence does not end with.
var danglers = map[string]bool{
	"e": true, "ou": true, "de": true, "do": true, "da": true, "dos": true, "das": true, "com": true,
	"para": true, "por": true, "em": true, "no": true, "na": true, "nos": true, "nas": true, "um": true,
	"uma": true, "o": true, "a": true, "os": true, "as": true, "que": true, "ao": true, "sem": true,
	"sobre": true, "entre": true, "and": true, "or": true, "of": true, "to": true, "with": true,
	"for": true, "by": true, "in": true, "on": true, "the": true, "an": true, "that": true,
	"from": true, "into": true, "at": true,
}

// plainWords returns the words of a text, lower case, without accents or
// punctuation.
func plainWords(s string) []string {
	return strings.FieldsFunc(foldASCII(strings.ToLower(s)), func(r rune) bool { return !isWordRune(r) })
}

// truncated reports whether a rewritten sentence looks cut short: it ends
// on a comma, a colon or a word that needs a continuation ("com", "and"),
// or it stops where a cited fact goes on, with what follows in the fact
// nowhere in the sentence. In doubt the caller keeps the fact's text.
func truncated(text string, facts []string) bool {
	s := strings.TrimRight(strings.TrimSpace(text), " ")
	if s == "" {
		return false
	}
	if r, _ := utf8.DecodeLastRuneInString(s); strings.ContainsRune(",;:-(", r) {
		return true
	}
	words := plainWords(s)
	if len(words) == 0 {
		return false
	}
	if danglers[words[len(words)-1]] {
		return true
	}
	if len(words) < 3 {
		return false
	}
	tail := words[len(words)-3:]
	have := map[string]bool{}
	for _, w := range words {
		have[w] = true
	}
	for _, f := range facts {
		fw := plainWords(f)
		for i := 0; i+3 <= len(fw); i++ {
			if fw[i] != tail[0] || fw[i+1] != tail[1] || fw[i+2] != tail[2] {
				continue
			}
			missing := 0
			for _, w := range fw[i+3:] {
				if len(w) >= 4 && !have[w] {
					missing++
				}
			}
			if missing >= 2 {
				return true
			}
		}
	}
	return false
}
