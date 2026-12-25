package match

import (
	"regexp"
	"strings"
	"unicode"

	"github.com/victorcamposr/jobpilot/internal/profile"
)

// VocabTerm is one technology jobpilot recognizes in text: an entry of the
// tech dictionary, a profile skill, or both when the profile has a skill of
// the dictionary (then the aliases of both count).
type VocabTerm struct {
	Name  string
	Skill *profile.Skill // nil when the profile lacks it
	term
}

// In reports whether the term appears in a job posting. Go needs context
// there ("go" is a common word, see HasGo).
func (t *VocabTerm) In(text string) bool { return t.in(text) }

// strictGoRe finds Go in text written by or for the candidate, where a
// capitalized "Go" is the language.
var strictGoRe = regexp.MustCompile(`(?:^|[^` + wordChar + `])(?:Go|(?i:golang))(?:$|[^` + wordChar + `])`)

// InProse reports whether the term appears in resume text. It differs from In
// only for Go: any capitalized "Go" counts.
func (t *VocabTerm) InProse(text string) bool {
	if t.isGo {
		return strictGoRe.MatchString(text)
	}
	return t.in(text)
}

var golangWordRe = regexp.MustCompile(`(?i)golang`)

// Locate finds the term in a job posting and returns the spelling the job
// uses ("Golang", "microsserviços", "RESTful") and the byte offset of its
// first appearance. ok is false when the job does not name it.
func (t *VocabTerm) Locate(text string) (form string, pos int, ok bool) {
	if t.isGo {
		if !t.in(text) {
			return "", 0, false
		}
		if loc := golangWordRe.FindStringIndex(text); loc != nil {
			return "Golang", loc[0], true
		}
		if i := strings.Index(text, "Go"); i >= 0 {
			return "Go", i, true
		}
		return "Go", 0, true
	}
	pos = -1
	for _, re := range t.res {
		m := re.FindStringSubmatchIndex(text)
		if len(m) < 4 {
			continue
		}
		if pos < 0 || m[2] < pos {
			pos, form = m[2], text[m[2]:m[3]]
		}
	}
	if pos < 0 {
		return "", 0, false
	}
	return form, pos, true
}

// Forms returns every spelling of the term found in resume text (see
// InProse), in order of appearance.
func (t *VocabTerm) Forms(text string) []string {
	var out []string
	if t.isGo {
		for _, m := range strictGoRe.FindAllString(text, -1) {
			out = append(out, strings.TrimFunc(m, func(r rune) bool { return !unicode.IsLetter(r) }))
		}
		return out
	}
	for _, re := range t.res {
		for _, m := range re.FindAllStringSubmatch(text, -1) {
			out = append(out, m[1])
		}
	}
	return out
}

// Vocab is the set of technologies recognized for one profile: the tech
// dictionary plus every profile skill.
type Vocab struct {
	terms []*VocabTerm
}

// NewVocab builds the vocabulary of a profile. A dictionary entry is linked
// to the profile skill that has its name or one of its aliases, and the
// skill's own aliases are added to it; skills the dictionary lacks become
// terms of their own. A skill's labels count as aliases.
func NewVocab(p *profile.Profile) *Vocab {
	v := &Vocab{}
	linked := map[string]bool{}
	for _, d := range TechDict {
		t := &VocabTerm{Name: d.Name, term: newTerm(d.Name, d.Aliases, d.CaseSensitive)}
		for _, name := range append([]string{d.Name}, d.Aliases...) {
			if s, ok := p.Skill(name); ok {
				t.Skill = &s
				linked[s.Name] = true
				extra := newTerm(s.Name, s.Terms()[1:], false)
				t.res = append(t.res, extra.res...)
				t.must = append(t.must, extra.must...)
				t.isGo = t.isGo || extra.isGo
				break
			}
		}
		v.terms = append(v.terms, t)
	}
	for i := range p.Skills {
		s := p.Skills[i]
		if linked[s.Name] {
			continue
		}
		v.terms = append(v.terms, &VocabTerm{Name: s.Name, Skill: &s, term: newTerm(s.Name, s.Terms()[1:], false)})
	}
	return v
}

// Terms returns every term, dictionary order first, then profile-only skills.
func (v *Vocab) Terms() []*VocabTerm { return v.terms }

// Term looks a term up by its name, case-insensitively.
func (v *Vocab) Term(name string) (*VocabTerm, bool) {
	for _, t := range v.terms {
		if strings.EqualFold(t.Name, name) {
			return t, true
		}
	}
	return nil, false
}

// ForSkill returns the term of a profile skill, given its name or an alias.
func (v *Vocab) ForSkill(skill string) (*VocabTerm, bool) {
	for _, t := range v.terms {
		if t.Skill == nil {
			continue
		}
		for _, n := range t.Skill.Terms() {
			if strings.EqualFold(strings.TrimSpace(n), strings.TrimSpace(skill)) {
				return t, true
			}
		}
	}
	return nil, false
}

// FindProse returns the terms that appear in resume text (see InProse).
func (v *Vocab) FindProse(text string) []*VocabTerm {
	var out []*VocabTerm
	for _, t := range v.terms {
		if t.InProse(text) {
			out = append(out, t)
		}
	}
	return out
}
