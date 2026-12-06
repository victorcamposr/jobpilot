package answer

import (
	"regexp"
)

// English levels on one ladder, so a stated level can be matched to any
// scale a form uses (CEFR letters, words in English or Portuguese).
const (
	engUnknown = iota
	engBasic
	engPreIntermediate
	engIntermediate
	engUpperIntermediate
	engAdvanced
	engFluent
	engNative
)

var englishLadder = []struct {
	re    *regexp.Regexp
	level int
}{
	{regexp.MustCompile(`\b(native|nativo|lingua materna|bilingual|bilingue)\b`), engNative},
	{regexp.MustCompile(`\b(c2|proficiency|proficient|fluent|fluente|fluencia)\b`), engFluent},
	{regexp.MustCompile(`\b(c1|advanced|avancado)\b`), engAdvanced},
	{regexp.MustCompile(`\b(b2|upper.?intermediate|intermediario.?avancado|intermediate.?advanced)\b`), engUpperIntermediate},
	{regexp.MustCompile(`\b(a2|pre.?intermediate|pre.?intermediario|elementary|elementar)\b`), engPreIntermediate},
	{regexp.MustCompile(`\b(b1|intermediate|intermediario|conversational|conversacional)\b`), engIntermediate},
	{regexp.MustCompile(`\b(a1|basic|basico|beginner|iniciante|limited|limitado)\b`), engBasic},
}

// EnglishLevel maps a level written in any common scale to the ladder.
func EnglishLevel(s string) int {
	f := Fold(s)
	for _, e := range englishLadder {
		if e.re.MatchString(f) {
			return e.level
		}
	}
	return engUnknown
}

var englishWords = map[int][2]string{
	engBasic:             {"Basic (A2)", "Básico"},
	engPreIntermediate:   {"Pre-intermediate (A2)", "Pré-intermediário"},
	engIntermediate:      {"Intermediate (B1)", "Intermediário"},
	engUpperIntermediate: {"Upper intermediate (B2)", "Intermediário avançado"},
	engAdvanced:          {"Advanced (C1)", "Avançado"},
	engFluent:            {"Fluent (C2)", "Fluente"},
	engNative:            {"Native", "Nativo"},
}

// englishText writes a level for a free-text field.
func englishText(level int, l Lang) string {
	w, ok := englishWords[level]
	if !ok {
		return ""
	}
	return pick(l, w[0], w[1])
}

// pickEnglish returns the option on the same level, else the closest one
// below it (never above).
func pickEnglish(level int, options []string) int {
	best, bestLevel := -1, -1
	for i, o := range options {
		ol := EnglishLevel(o)
		if ol == engUnknown || ol > level {
			continue
		}
		if ol > bestLevel {
			best, bestLevel = i, ol
		}
	}
	return best
}
