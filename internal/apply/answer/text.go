package answer

import (
	"regexp"
	"strings"
	"unicode"
)

var accentFolder = strings.NewReplacer(
	"á", "a", "à", "a", "â", "a", "ã", "a", "ä", "a",
	"é", "e", "è", "e", "ê", "e", "ë", "e",
	"í", "i", "ì", "i", "î", "i", "ï", "i",
	"ó", "o", "ò", "o", "ô", "o", "õ", "o", "ö", "o",
	"ú", "u", "ù", "u", "û", "u", "ü", "u",
	"ç", "c", "ñ", "n",
	"Á", "a", "À", "a", "Â", "a", "Ã", "a",
	"É", "e", "Ê", "e", "Í", "i", "Ó", "o", "Ô", "o", "Õ", "o", "Ú", "u", "Ç", "c",
	"’", "'", "‘", "'", "“", "\"", "”", "\"", "–", "-", "—", "-",
	"✱", "", " ", " ",
)

var spaces = regexp.MustCompile(`\s+`)

// Fold lower-cases s, drops Portuguese and Spanish accents, the required
// markers forms append ("*", "✱") and collapses spaces. Question patterns are
// written against folded text.
func Fold(s string) string {
	// Pages written in decomposed form ("a" + U+0303) lose their combining
	// marks here, so "Não" folds the same either way.
	s = strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Mn, r) {
			return -1
		}
		return r
	}, s)
	s = accentFolder.Replace(strings.ToLower(s))
	s = strings.TrimSpace(spaces.ReplaceAllString(s, " "))
	s = strings.TrimRight(s, "* ")
	s = strings.TrimSpace(strings.TrimSuffix(s, "(required)"))
	s = strings.TrimSpace(strings.TrimSuffix(s, "(obrigatorio)"))
	return strings.TrimRight(s, "* ")
}

// Lang is the language a question is written in.
type Lang string

const (
	PT Lang = "pt"
	EN Lang = "en"
)

var (
	ptWords = regexp.MustCompile(`\b(voce|qual|quais|sua|seu|seus|suas|de|da|do|das|dos|com|para|nao|sim|anos|experiencia|possui|tem|informe|descreva|como|empresa|vaga|trabalho|nome|sobrenome|pretensao|salarial|cargo|atual|cidade|pais|telefone|curriculo|em|uma|um|na|no|e|ja|conhecimento|quando|nivel|ingles)\b`)
	enWords = regexp.MustCompile(`\b(you|your|what|which|how|do|does|have|years|experience|with|the|of|in|are|is|name|first|last|phone|company|current|location|resume|cover|letter|salary|expected|level|english|please|describe|why|when|start|are|work|authorized)\b`)
)

// DetectLang guesses the language of a question or a job description from
// common words. Ties go to English.
func DetectLang(s string) Lang {
	f := Fold(s)
	if len(f) > 6000 {
		f = f[:6000]
	}
	pt := len(ptWords.FindAllStringIndex(f, -1))
	en := len(enWords.FindAllStringIndex(f, -1))
	if pt > en {
		return PT
	}
	return EN
}

func pick(l Lang, en, pt string) string {
	if l == PT {
		return pt
	}
	return en
}
