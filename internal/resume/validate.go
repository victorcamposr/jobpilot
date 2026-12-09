package resume

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/victorcamposr/jobpilot/internal/match"
	"github.com/victorcamposr/jobpilot/internal/profile"
)

// citable is one piece of profile text a generated sentence can cite: a fact,
// or the one-line description of an entry.
type citable struct {
	id     string
	entry  string // id of the role or project it belongs to
	text   string
	terms  map[string]bool // vocabulary terms of its skills
	extra  string          // more text that backs seniority words (the role title)
	isLine bool
	// project is true for a fact of a personal project.
	project bool
	// skills are the profile skills the fact lists.
	skills []profile.Skill
}

// Validator checks generated text against the facts it cites. It is the
// core of the truth rule: anything it cannot trace back is refused.
type Validator struct {
	p       *profile.Profile
	vocab   *match.Vocab
	sources map[string]*citable
	// studying holds the vocabulary terms of skills still being learned.
	studying map[string]bool
	// leads are the languages a headline must name (the job's, see
	// leadLanguages); nil: Go, when the profile has used it.
	leads []profile.Skill
}

// NewValidator indexes the facts of a profile.
func NewValidator(p *profile.Profile, vocab *match.Vocab) *Validator {
	v := &Validator{p: p, vocab: vocab, sources: map[string]*citable{}, studying: map[string]bool{}}
	add := func(entry, title string, project bool, facts []profile.Fact) {
		for _, f := range facts {
			s := &citable{id: f.ID, entry: entry, text: f.Text, terms: map[string]bool{}, extra: title, project: project}
			for _, sk := range f.Skills {
				if t, ok := vocab.ForSkill(sk); ok {
					s.terms[t.Name] = true
				}
				if ps, ok := p.Skill(sk); ok {
					s.skills = append(s.skills, ps)
				}
			}
			v.sources[f.ID] = s
		}
	}
	for _, e := range p.Experience {
		add(e.ID, e.Title+"\n"+e.TitleEN, false, e.Facts)
		if e.SummaryLine != "" {
			v.sources[lineID(e.ID)] = &citable{id: lineID(e.ID), entry: e.ID, text: e.SummaryLine, terms: map[string]bool{}, extra: e.Title, isLine: true}
		}
	}
	for _, pr := range p.Projects {
		add(pr.ID, "", true, pr.Facts)
	}
	for _, t := range vocab.Terms() {
		if t.Skill != nil && t.Skill.Evidence == profile.EvidenceStudying {
			v.studying[t.Name] = true
		}
	}
	return v
}

// lineID is the id under which an entry's summary line can be cited.
func lineID(entry string) string { return entry + "#line" }

// Scope of a sentence: which facts it may cite.
type Scope struct {
	// Entry, when set, limits the citations to facts of that role or
	// project: a bullet under one job cannot borrow a fact of another.
	Entry string
	// Summary marks the summary, where naming a studying skill is a claim
	// of experience.
	Summary bool
	// NoFactsOK accepts text that cites no fact, as a motivation answer
	// may. With nothing cited, every technology, number and seniority word
	// in it is unbacked and refused.
	NoFactsOK bool
}

// Check returns why a generated sentence is refused, or "" when it is
// backed by the facts it cites.
func (v *Validator) Check(text string, factIDs []string, scope Scope) string {
	if strings.TrimSpace(text) == "" {
		return "empty text"
	}
	var cited []*citable
	for _, id := range factIDs {
		s, ok := v.sources[id]
		if !ok {
			return fmt.Sprintf("unknown fact id %q", id)
		}
		if scope.Entry != "" && s.entry != scope.Entry {
			return fmt.Sprintf("fact %q belongs to %q, not to %q", id, s.entry, scope.Entry)
		}
		cited = append(cited, s)
	}
	if len(cited) == 0 && !scope.NoFactsOK {
		return "no fact id"
	}
	if scope.Summary && !projectWordRe.MatchString(text) {
		for _, s := range cited {
			if s.project {
				return fmt.Sprintf("restates project fact %q without saying it was a personal project", s.id)
			}
		}
	}

	for _, t := range v.vocab.FindProse(text) {
		// Studying skills print only in the skills section: in the summary
		// or in a bullet they read as experience.
		if (scope.Summary || scope.Entry != "") && v.studying[t.Name] {
			return fmt.Sprintf("claims %s, a skill still being studied, as experience", t.Name)
		}
		if form := unbackedForm(t, text, cited); form != "" {
			if form == t.Name {
				return fmt.Sprintf("names %s, which the cited facts do not mention", t.Name)
			}
			return fmt.Sprintf("names %s (%s), which the cited facts do not mention", form, t.Name)
		}
	}

	var backing strings.Builder
	for _, s := range cited {
		backing.WriteString(s.text + "\n" + s.extra + "\n")
	}
	have := numbers(backing.String())
	for _, n := range numberList(text) {
		if !have[n] {
			return fmt.Sprintf("number %s is not in the cited facts", n)
		}
	}
	if w := unsupportedTitle(text, backing.String()); w != "" {
		return fmt.Sprintf("seniority or credential word %q is not supported by the cited facts", w)
	}
	return ""
}

// CheckHeadline validates a generated headline: it may name any skill the
// candidate has used (not one still being studied), no number the profile
// headline lacks, and no seniority word the current title lacks. It must say
// back-end and name the languages the headline leads with.
func (v *Validator) CheckHeadline(text string) string {
	if strings.TrimSpace(text) == "" {
		return "empty text"
	}
	leads := v.leads
	if leads == nil {
		if g, ok := v.p.Skill("Go"); ok && g.Evidence != profile.EvidenceStudying {
			leads = []profile.Skill{g}
		}
	}
	for _, t := range v.vocab.FindProse(text) {
		if t.Skill == nil {
			return fmt.Sprintf("names %s, which is not in the profile", t.Name)
		}
		if t.Skill.Evidence == profile.EvidenceStudying {
			return fmt.Sprintf("claims %s, a skill still being studied, as experience", t.Name)
		}
		lead := slices.ContainsFunc(leads, func(l profile.Skill) bool { return l.Name == t.Skill.Name })
		if !lead && !v.listed(t.Skill) && !t.InProse(v.p.Headline) {
			return fmt.Sprintf("names %s, which no fact lists in its skills", t.Name)
		}
		for _, form := range t.Forms(text) {
			if !isSkillForm(t.Skill, form) && !containsFold(v.p.Headline, form) && !inSkillForm(t.Skill, form, text) {
				return fmt.Sprintf("names %s, which is not how the profile spells %s", form, t.Name)
			}
		}
	}
	if !backEndRe.MatchString(text) {
		return "does not say back-end"
	}
	for _, l := range leads {
		if lt, ok := v.vocab.ForSkill(l.Name); ok && !lt.InProse(text) {
			return "does not name " + l.Name
		}
	}
	backing := v.p.Headline
	if len(v.p.Experience) > 0 {
		backing += "\n" + v.p.Experience[0].Title + "\n" + v.p.Experience[0].TitleEN
	}
	have := numbers(backing)
	for _, n := range numberList(text) {
		if !have[n] {
			return fmt.Sprintf("number %s is not in the profile headline", n)
		}
	}
	if w := unsupportedTitle(text, backing); w != "" {
		return fmt.Sprintf("seniority or credential word %q is not supported by the current title", w)
	}
	return ""
}

// unbackedForm returns the first spelling of t in text that the cited facts
// do not back, or "". A spelling is backed when a cited fact's text has it,
// or when it is the name or an alias of a profile skill a cited fact lists
// (also when the dictionary files that spelling under another term:
// "MariaDB" is a MySQL alias there, and a skill of its own in a profile).
// Matching on the spelling, not only on the term, keeps "EKS" out of a
// bullet whose fact only says Kubernetes.
func unbackedForm(t *match.VocabTerm, text string, cited []*citable) string {
	for _, form := range t.Forms(text) {
		ok := false
		for _, s := range cited {
			if containsFold(s.text, form) || (s.terms[t.Name] && isSkillForm(t.Skill, form)) {
				ok = true
				break
			}
			for i := range s.skills {
				if isSkillForm(&s.skills[i], form) {
					ok = true
				}
			}
			if ok {
				break
			}
		}
		if !ok {
			return form
		}
	}
	return ""
}

// isSkillForm reports whether form is the name or an alias of the skill,
// or its plural ("code reviews" for "Code review"; the vocabulary matches
// plurals, see match.pluralizable).
func isSkillForm(s *profile.Skill, form string) bool {
	if s == nil {
		return false
	}
	f := foldKey(form)
	for _, n := range s.Terms() {
		if k := foldKey(n); k == f || k+"s" == f {
			return true
		}
	}
	return false
}

// inSkillForm reports whether form is only a piece of a profile spelling of
// s that text names: the dictionary alias "Node" also matches inside
// "Node.js", which is how the profile writes it.
func inSkillForm(s *profile.Skill, form, text string) bool {
	if s == nil {
		return false
	}
	for _, n := range s.Terms() {
		if len(n) > len(form) && containsFold(n, form) && containsFold(text, n) {
			return true
		}
	}
	return false
}

// foldKey lowercases and drops spaces and hyphens: "event driven" and
// "Event-driven" are the same spelling.
func foldKey(s string) string {
	return strings.NewReplacer(" ", "", "-", "", "\u00a0", "").Replace(strings.ToLower(strings.TrimSpace(s)))
}

func containsFold(hay, needle string) bool {
	return strings.Contains(foldKey(hay), foldKey(needle))
}

// projectWordRe finds the words that place a summary sentence in a personal
// project, so a project fact never reads as work at a company.
var projectWordRe = regexp.MustCompile(`(?i)\b(projetos?|projects?|open[- ]source|pessoa(l|is)|personal|pr[óo]prios?|side)\b`)

var backEndRe = regexp.MustCompile(`(?i)back[- ]?end`)

// titleGroups are seniority and credential words. A word is allowed when any
// word of its group appears in the backing text: "líder eleito" in a fact
// backs "leader election" in its translation.
var titleGroups = []*regexp.Regexp{
	regexp.MustCompile(`(?i)\b(senior|s[êe]nior|sr)\b`),
	regexp.MustCompile(`(?i)\b(lead|leads|leading|led|leader|leaders|leadership|l[íi]der\w*|lideran[çc]a|lidera\w*|lider[eo]i?)\b`),
	regexp.MustCompile(`(?i)\b(specialist|specialists|especialista\w*)\b`),
	regexp.MustCompile(`(?i)\b(certified|certification|certificate|certificad[oa]s?|certifica[çc][ãa]o|certifica[çc][õo]es)\b`),
	regexp.MustCompile(`(?i)\b(expert|experts|expertise)\b`),
	regexp.MustCompile(`(?i)\b(principal|staff)\s+(engineer|developer|software|back-?end)`),
}

// unsupportedTitle returns the first seniority or credential word of text
// that the backing text does not support.
func unsupportedTitle(text, backing string) string {
	for _, re := range titleGroups {
		if m := re.FindString(text); m != "" && !re.MatchString(backing) {
			return m
		}
	}
	return ""
}

var (
	numRe = regexp.MustCompile(`\d+(?:[.,]\d+)*`)
	// numberWords maps spelled-out numbers to digits; "one", "um" and "uma"
	// are left out because they are mostly articles and pronouns.
	numberWords = map[string]string{
		"two": "2", "three": "3", "four": "4", "five": "5", "six": "6", "seven": "7", "eight": "8", "nine": "9",
		"ten": "10", "eleven": "11", "twelve": "12", "fifteen": "15", "twenty": "20", "thirty": "30", "fifty": "50",
		"hundred": "100", "thousand": "1000", "dozen": "12", "dozens": "12",
		"dois": "2", "duas": "2", "três": "3", "tres": "3", "quatro": "4", "cinco": "5", "seis": "6", "sete": "7",
		"oito": "8", "nove": "9", "dez": "10", "onze": "11", "doze": "12", "quinze": "15", "vinte": "20",
		"trinta": "30", "cinquenta": "50", "cem": "100", "cento": "100", "mil": "1000", "dezenas": "12",
	}
)

// numberList returns the numbers of a text, normalized: digits only, with
// separators dropped, and spelled-out numbers as digits. A digit glued to a
// letter before it is part of a name (p99, Argon2id, AES-256 counts).
func numberList(text string) []string {
	var out []string
	for _, loc := range numRe.FindAllStringIndex(text, -1) {
		if loc[0] > 0 {
			prev := []rune(text[:loc[0]])
			if r := prev[len(prev)-1]; unicode.IsLetter(r) {
				continue
			}
		}
		out = append(out, strings.NewReplacer(".", "", ",", "").Replace(text[loc[0]:loc[1]]))
	}
	for _, w := range strings.FieldsFunc(strings.ToLower(text), func(r rune) bool { return !unicode.IsLetter(r) }) {
		if n, ok := numberWords[w]; ok {
			out = append(out, n)
		}
	}
	return out
}

func numbers(text string) map[string]bool {
	m := map[string]bool{}
	for _, n := range numberList(text) {
		m[n] = true
	}
	return m
}

// listed reports whether a fact lists the skill in its skills: the headline
// names only skills a fact backs.
func (v *Validator) listed(s *profile.Skill) bool {
	for _, f := range v.p.Facts() {
		for _, sk := range f.Skills {
			if isSkillForm(s, sk) {
				return true
			}
		}
	}
	return false
}
