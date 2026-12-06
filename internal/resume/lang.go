package resume

import (
	"strings"
	"unicode"
)

var (
	ptWords = setOf("de", "para", "com", "você", "voce", "uma", "não", "nao", "experiência", "experiencia",
		"conhecimento", "vaga", "nós", "nossa", "nosso", "desenvolvimento", "sistemas", "dos", "das", "em", "na",
		"são", "ser", "requisitos", "benefícios", "trabalho", "equipe", "atuar", "pessoa", "também")
	enWords = setOf("the", "and", "with", "you", "your", "we", "our", "experience", "for", "of", "to", "in", "is",
		"are", "will", "team", "work", "requirements", "benefits", "about", "role", "this", "who", "what", "be")
)

func setOf(words ...string) map[string]bool {
	m := make(map[string]bool, len(words))
	for _, w := range words {
		m[w] = true
	}
	return m
}

// DetectLang says whether a text is mostly Portuguese or English, by counting
// common words. Ties and empty text go to English.
func DetectLang(text string) Lang {
	pt, en := 0, 0
	for _, w := range strings.FieldsFunc(strings.ToLower(text), func(r rune) bool {
		return !unicode.IsLetter(r)
	}) {
		if ptWords[w] {
			pt++
		}
		if enWords[w] {
			en++
		}
	}
	if pt > en {
		return PT
	}
	return EN
}
