package resume

import (
	"sort"
	"strings"
	"unicode"

	"github.com/victorcamposr/jobpilot/internal/match"
	"github.com/victorcamposr/jobpilot/internal/profile"
)

// JobTerm is a technology the job names, with what the profile has of it.
type JobTerm struct {
	Name     string  // vocabulary name
	Form     string  // spelling in the job
	Pos      int     // offset of its first appearance in title + description
	Weight   float64 // weight of its best section
	Required bool    // title, requirements or tags
	// Evidence of the profile skill; empty when the profile lacks it.
	Evidence profile.Evidence
	// Backed is true when some fact of the profile names it.
	Backed bool
}

// Coverable reports whether the resume may claim the term: the profile has
// it from work or a project.
func (t JobTerm) Coverable() bool {
	return t.Evidence == profile.EvidenceWork || t.Evidence == profile.EvidenceProject
}

// requiredWeight is the lowest section weight that counts as required:
// title and requirements (1.0) and tags (0.8).
const requiredWeight = 0.8

// jobTerms lists the job's technologies in the order the job names them.
func jobTerms(vocab *match.Vocab, hits []match.Hit, jobText string, facts []profile.Fact, factTerms func(profile.Fact) map[string]bool) []JobTerm {
	backed := map[string]bool{}
	for _, f := range facts {
		for n := range factTerms(f) {
			backed[n] = true
		}
	}
	var out []JobTerm
	for _, h := range hits {
		vt, ok := vocab.Term(h.Term)
		if !ok {
			continue
		}
		jt := JobTerm{Name: h.Term, Form: h.Term, Pos: len(jobText), Weight: h.Weight, Required: h.Weight >= requiredWeight,
			Evidence: h.Evidence, Backed: backed[h.Term]}
		if form, pos, ok := vt.Locate(jobText); ok {
			jt.Form, jt.Pos = form, pos
		}
		out = append(out, jt)
	}
	sort.SliceStable(out, func(a, b int) bool { return out[a].Pos < out[b].Pos })
	return out
}

// displayName is how the resume writes a profile skill: the job's spelling
// when it is one of the skill's own names (never a dictionary alias the
// profile does not list: "EKS" is not "Kubernetes"), with the long form of
// an acronym spelled out once, "Amazon Web Services (AWS)".
func displayName(s profile.Skill, jobForm string) string {
	name := s.Name
	if jobForm != "" && isSkillForm(&s, jobForm) {
		name = jobForm
		if strings.ToLower(jobForm) == jobForm {
			// "golang" in the job: keep the profile's capitalization.
			for _, n := range s.Terms() {
				if strings.EqualFold(n, jobForm) {
					name = n
				}
			}
			// A plain word from the prose ("integrações") opens with a
			// capital in a skills list; "k8s" stays as written.
			if !strings.ContainsAny(name, "0123456789") {
				r := []rune(name)
				r[0] = unicode.ToUpper(r[0])
				name = string(r)
			}
		}
	}
	long, acr := acronymPair(s)
	if acr != "" && (strings.EqualFold(name, long) || strings.EqualFold(name, acr)) {
		return titleWords(long) + " (" + acr + ")"
	}
	return name
}

// acronymPair finds a long form and an acronym of the same skill, where the
// acronym is made of the initials of the long form: "Amazon Web Services"
// and "AWS", "Dead letter queue" and "DLQ".
func acronymPair(s profile.Skill) (long, acr string) {
	terms := s.Terms()
	for _, a := range terms {
		if !isAcronym(a) {
			continue
		}
		for _, l := range terms {
			if l != a && initials(l) == strings.ToUpper(a) {
				return l, a
			}
		}
	}
	return "", ""
}

func isAcronym(s string) bool {
	if len(s) < 2 || len(s) > 6 {
		return false
	}
	for _, r := range s {
		if !unicode.IsUpper(r) {
			return false
		}
	}
	return true
}

func initials(s string) string {
	var b strings.Builder
	for _, w := range strings.FieldsFunc(s, func(r rune) bool { return r == ' ' || r == '-' }) {
		b.WriteRune(unicode.ToUpper([]rune(w)[0]))
	}
	return b.String()
}

// titleWords capitalizes the first letter of every word.
func titleWords(s string) string {
	words := strings.Fields(s)
	for i, w := range words {
		parts := strings.Split(w, "-")
		for k, p := range parts {
			r := []rune(p)
			if len(r) > 0 {
				r[0] = unicode.ToUpper(r[0])
			}
			parts[k] = string(r)
		}
		words[i] = strings.Join(parts, "-")
	}
	return strings.Join(words, " ")
}

// Coverage is the ATS self-score: how many of the job's required terms the
// resume names, and where.
type Coverage struct {
	Required  []string // every required term, in job order
	Coverable []string // required terms the profile has (work or project)
	Backed    []string // coverable terms some fact names: they can reach the experience section
	Gaps      []string // required terms the profile lacks; never inserted
	Studying  []string // required terms the profile is still learning

	InSkills     []string
	InExperience []string // experience and project bullets
	InSummary    []string
	Missing      []string // coverable terms the resume does not name at all
	// MissingInExperience are backed terms no bullet names yet.
	MissingInExperience []string
}

func pct(n, of int) int {
	if of == 0 {
		return 100
	}
	return (100*n + of/2) / of
}

// SkillsPct, ExperiencePct and TotalPct are shares of the coverable terms.
func (c Coverage) SkillsPct() int     { return pct(len(c.InSkills), len(c.Coverable)) }
func (c Coverage) ExperiencePct() int { return pct(len(c.InExperience), len(c.Coverable)) }
func (c Coverage) TotalPct() int      { return pct(len(c.Coverable)-len(c.Missing), len(c.Coverable)) }

// BackedPct is the share of the terms a fact names that the bullets name.
func (c Coverage) BackedPct() int {
	return pct(len(c.Backed)-len(c.MissingInExperience), len(c.Backed))
}

// Coverage measures the doc against the job's required terms.
func (d *Doc) Coverage() Coverage {
	var c Coverage
	if d.vocab == nil {
		return c
	}
	var skills, exp, sum strings.Builder
	for _, g := range d.Skills {
		skills.WriteString(strings.Join(g.Skills, ", ") + "\n")
	}
	for _, e := range append(append([]Entry(nil), d.Experience...), d.Projects...) {
		exp.WriteString(e.Line + "\n")
		for _, b := range e.Bullets {
			exp.WriteString(b.Text + "\n")
		}
	}
	for _, b := range d.Summary {
		sum.WriteString(b.Text + "\n")
	}
	for _, t := range d.Terms {
		if !t.Required {
			continue
		}
		c.Required = append(c.Required, t.Name)
		switch {
		case t.Evidence == "":
			c.Gaps = append(c.Gaps, t.Name)
			continue
		case t.Evidence == profile.EvidenceStudying:
			c.Studying = append(c.Studying, t.Name)
			continue
		}
		c.Coverable = append(c.Coverable, t.Name)
		if t.Backed {
			c.Backed = append(c.Backed, t.Name)
		}
		vt, ok := d.vocab.Term(t.Name)
		if !ok {
			continue
		}
		inS, inE, inSum := vt.InProse(skills.String()), vt.InProse(exp.String()), vt.InProse(sum.String())
		if inS {
			c.InSkills = append(c.InSkills, t.Name)
		}
		if inE {
			c.InExperience = append(c.InExperience, t.Name)
		} else if t.Backed {
			c.MissingInExperience = append(c.MissingInExperience, t.Name)
		}
		if inSum {
			c.InSummary = append(c.InSummary, t.Name)
		}
		if !inS && !inE && !inSum {
			c.Missing = append(c.Missing, t.Name)
		}
	}
	return c
}

// plainReplacer turns typographic characters that some ATS parsers mangle
// into plain ones.
var plainReplacer = strings.NewReplacer(
	"\u2014", "-", "\u2013", "-", "\u2012", "-", "\u2212", "-",
	"\u2018", "'", "\u2019", "'", "\u201c", `"`, "\u201d", `"`,
	"\u2026", "...", "\u00a0", " ", "\u202f", " ", "\u2009", " ",
	"\u2022", "-", "\u25cf", "-", "\u25aa", "-", "\u2192", "->",
	"\ufb01", "fi", "\ufb02", "fl", "\u200b", "",
)

func plain(s string) string { return strings.TrimSpace(plainReplacer.Replace(s)) }

// plainDoc applies plain to every text of the doc.
func (d *Doc) plainDoc() {
	fix := func(bs []Bullet) {
		for i := range bs {
			bs[i].Text = plain(bs[i].Text)
		}
	}
	d.Headline = plain(d.Headline)
	fix(d.Summary)
	for i := range d.Skills {
		for k := range d.Skills[i].Skills {
			d.Skills[i].Skills[k] = plain(d.Skills[i].Skills[k])
		}
	}
	for _, es := range [][]Entry{d.Experience, d.Projects} {
		for i := range es {
			es[i].Line = plain(es[i].Line)
			fix(es[i].Bullets)
		}
	}
}
