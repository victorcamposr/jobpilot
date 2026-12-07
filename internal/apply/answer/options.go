package answer

import (
	"math"
	"regexp"
	"strconv"
	"strings"
)

var (
	yesOption = regexp.MustCompile(`^(yes|sim|si|y|true|i do|i am|i have|i agree|eu (tenho|sou|possuo)|tenho|possuo|sou)\b`)
	noOption  = regexp.MustCompile(`^(no|nao|n|false|i do not|i don't|i am not|i have not|eu nao)\b`)
	// Options that only look like yes or no.
	notYesNo = regexp.MustCompile(`^(not (sure|applicable)|no preference|nao (sei|se aplica)|n/a)`)
)

// IsYes reports whether an answer or option means yes.
func IsYes(s string) bool {
	f := Fold(s)
	// "I do not consent" starts like "I do".
	return yesOption.MatchString(f) && !noOption.MatchString(f) && !notYesNo.MatchString(f)
}

// IsNo reports whether an answer or option means no.
func IsNo(s string) bool {
	f := Fold(s)
	return noOption.MatchString(f) && !notYesNo.MatchString(f)
}

// synonyms maps an answer to the option wordings that mean the same; the
// first one present wins. LinkedIn is a social network and a job board.
var synonyms = map[string][]string{
	"brazil":   {"brasil", "brazil", "br"},
	"brasil":   {"brasil", "brazil", "br"},
	"linkedin": {"linkedin", "redes sociais", "rede social", "social media", "social network", "job board", "site de emprego", "sites de emprego"},
}

// PickOption returns the index of the option that best matches value:
// the same text, the same yes/no meaning, a country synonym, or the longest
// option contained in value (or containing it). -1 when none fits.
func PickOption(value string, options []string) int {
	v := Fold(value)
	if v == "" || len(options) == 0 {
		return -1
	}
	folded := make([]string, len(options))
	for i, o := range options {
		folded[i] = Fold(o)
		if folded[i] == v {
			return i
		}
	}
	for _, syn := range synonyms[v] {
		for i, o := range folded {
			if o == syn || strings.HasPrefix(o, syn+" ") || strings.HasPrefix(o, syn+" (") {
				return i
			}
		}
	}
	if IsYes(value) || IsNo(value) {
		want := IsYes(value)
		for i, o := range options {
			if (want && IsYes(o)) || (!want && IsNo(o)) {
				return i
			}
		}
	}
	best, bestLen := -1, 0
	for i, o := range folded {
		if len(o) < 3 && len(v) >= 3 {
			continue
		}
		if strings.Contains(v, o) || strings.Contains(o, v) {
			n := min(len(o), len(v))
			if n > bestLen {
				best, bestLen = i, n
			}
		}
	}
	return best
}

var (
	numToken  = regexp.MustCompile(`(\d{1,3}(?:[.,]\d{3})+(?:[.,]\d{1,2})?|\d+(?:[.,]\d+)?)\s*(k|mil)?\b`)
	lessThan  = regexp.MustCompile(`\b(less than|under|below|menos de|abaixo de|inferior a|ate|up to|no more than)\b`)
	moreThan  = regexp.MustCompile(`\b(more than|over|above|mais de|acima de|superior a|at least|pelo menos|a partir de|or more|ou mais)\b|\+`)
	noneWords = regexp.MustCompile(`^(none|no experience|nenhum|nenhuma|sem experiencia|nunca)\b`)
)

// ParseNumber reads one amount written the Brazilian or the American way:
// "10.000", "10,000", "10.000,00", "8.5k", "12 mil".
func ParseNumber(tok, suffix string) (float64, bool) {
	t := tok
	switch {
	case regexp.MustCompile(`^\d{1,3}(\.\d{3})+(,\d{1,2})?$`).MatchString(t): // 10.000,00
		t = strings.ReplaceAll(t, ".", "")
		t = strings.ReplaceAll(t, ",", ".")
	case regexp.MustCompile(`^\d{1,3}(,\d{3})+(\.\d{1,2})?$`).MatchString(t): // 10,000.00
		t = strings.ReplaceAll(t, ",", "")
	default:
		t = strings.ReplaceAll(t, ",", ".")
	}
	n, err := strconv.ParseFloat(t, 64)
	if err != nil {
		return 0, false
	}
	switch suffix {
	case "k", "mil":
		n *= 1000
	}
	return n, true
}

// Numbers returns every amount in s, in order.
func Numbers(s string) []float64 {
	var out []float64
	for _, m := range numToken.FindAllStringSubmatch(Fold(s), -1) {
		if n, ok := ParseNumber(m[1], m[2]); ok {
			out = append(out, n)
		}
	}
	return out
}

// Interval is a numeric range parsed from an option such as "1-2 years",
// "3+ anos", "Less than 1 year" or "R$ 5.000 a R$ 8.000".
type Interval struct {
	Lo, Hi         float64
	LoOpen, HiOpen bool
}

// Contains reports whether v falls in the interval.
func (r Interval) Contains(v float64) bool {
	if v < r.Lo || (r.LoOpen && v == r.Lo) {
		return false
	}
	if v > r.Hi || (r.HiOpen && v == r.Hi) {
		return false
	}
	return true
}

// ParseInterval reads a range from an option label.
func ParseInterval(s string) (Interval, bool) {
	f := Fold(s)
	if noneWords.MatchString(f) {
		return Interval{0, 0, false, false}, true
	}
	ns := Numbers(f)
	switch {
	case len(ns) >= 2:
		return Interval{Lo: ns[0], Hi: ns[1]}, true
	case len(ns) == 1 && lessThan.MatchString(f):
		strict := !strings.Contains(f, "ate") && !strings.Contains(f, "up to") && !strings.Contains(f, "no more than")
		return Interval{Lo: 0, Hi: ns[0], HiOpen: strict}, true
	case len(ns) == 1 && moreThan.MatchString(f):
		strict := strings.Contains(f, "more than") || strings.Contains(f, "mais de") || strings.Contains(f, "acima de") ||
			strings.Contains(f, "over") || strings.Contains(f, "above") || strings.Contains(f, "superior a")
		return Interval{Lo: ns[0], Hi: math.Inf(1), LoOpen: strict}, true
	case len(ns) == 1:
		return Interval{Lo: ns[0], Hi: ns[0]}, true
	}
	return Interval{}, false
}

// PickNumber returns the option whose range holds v, or -1.
func PickNumber(v float64, options []string) int {
	for i, o := range options {
		if r, ok := ParseInterval(o); ok && r.Contains(v) {
			return i
		}
	}
	// Single-number options ("1", "2", "3", "5+"): the largest not above v.
	best, bestLo := -1, -1.0
	for i, o := range options {
		if r, ok := ParseInterval(o); ok && r.Lo <= v && r.Lo > bestLo && r.Hi >= r.Lo {
			if r.Hi == r.Lo || math.IsInf(r.Hi, 1) {
				best, bestLo = i, r.Lo
			}
		}
	}
	return best
}

// declineOption matches the "prefer not to say" choice of demographic
// questions.
var declineOption = regexp.MustCompile(`(decline|prefer not|don'?t wish|do not wish|not wish to|rather not|not to (answer|disclose|say|self.?identify)|choose not|nao (desejo|quero|gostaria de) (informar|responder|declarar)|prefiro nao|nao informar|nao declarar)`)

// PickDecline returns the "prefer not to say" option, or -1.
func PickDecline(options []string) int {
	for i, o := range options {
		if declineOption.MatchString(Fold(o)) {
			return i
		}
	}
	return -1
}
