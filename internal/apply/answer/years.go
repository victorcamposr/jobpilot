package answer

import (
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/victorcamposr/jobpilot/internal/profile"
)

func monthIndex(ym string) (int, bool) {
	if len(ym) != 7 || ym[4] != '-' {
		return 0, false
	}
	y, err1 := strconv.Atoi(ym[:4])
	m, err2 := strconv.Atoi(ym[5:])
	if err1 != nil || err2 != nil || m < 1 || m > 12 {
		return 0, false
	}
	return y*12 + m - 1, true
}

// canonical returns the skill name a term resolves to in the profile.
func canonical(p *profile.Profile, term string) (profile.Skill, bool) {
	t := strings.TrimSpace(term)
	if s, ok := p.Skill(t); ok {
		return s, true
	}
	// "Golang" vs "Go", "Node" vs "Node.js", "postgres" vs "PostgreSQL".
	for _, alt := range []string{strings.TrimSuffix(t, ".js"), t + ".js", strings.TrimSuffix(strings.ToLower(t), "lang"), strings.ReplaceAll(t, " ", "")} {
		if s, ok := p.Skill(alt); ok {
			return s, true
		}
	}
	if strings.EqualFold(t, "golang") {
		return p.Skill("Go")
	}
	return profile.Skill{}, false
}

// ProfessionalYears counts the whole years of work experience with a skill:
// the months of every experience entry with a fact that cites the skill
// (overlaps counted once; an open entry runs to now), divided by 12 and
// rounded down. Projects never count. A skill outside the profile is 0.
func ProfessionalYears(p *profile.Profile, skill string, now time.Time) int {
	s, ok := canonical(p, skill)
	if !ok {
		return 0
	}
	months := map[int]bool{}
	nowIdx := now.Year()*12 + int(now.Month()) - 1
	for _, e := range p.Experience {
		uses := false
		for _, f := range e.Facts {
			for _, t := range f.Skills {
				if fs, ok := p.Skill(t); ok && fs.Name == s.Name {
					uses = true
				}
			}
		}
		if !uses {
			continue
		}
		start, ok := monthIndex(e.Start)
		if !ok {
			continue
		}
		end := nowIdx
		if e.End != "" {
			if end, ok = monthIndex(e.End); !ok {
				continue
			}
		}
		for m := start; m <= end && m <= nowIdx; m++ {
			months[m] = true
		}
	}
	return len(months) / 12
}

// usedInProject reports whether a project names the skill in its stack or
// facts.
func usedInProject(p *profile.Profile, s profile.Skill) bool {
	for _, pr := range p.Projects {
		for _, t := range pr.Stack {
			if fs, ok := p.Skill(t); ok && fs.Name == s.Name {
				return true
			}
		}
		for _, f := range pr.Facts {
			for _, t := range f.Skills {
				if fs, ok := p.Skill(t); ok && fs.Name == s.Name {
					return true
				}
			}
		}
	}
	return false
}

// HasExperience reports work or project evidence for a skill. Studying and
// unknown skills are false.
func HasExperience(p *profile.Profile, skill string) bool {
	s, ok := canonical(p, skill)
	if !ok {
		return false
	}
	switch s.Evidence {
	case profile.EvidenceWork, profile.EvidenceProject:
		return true
	}
	return usedInProject(p, s) && s.Evidence != profile.EvidenceStudying
}

// genericTech are words that mean "software work" as a whole rather than
// one technology: years of them come from years_backend.
var genericTech = regexp.MustCompile(`^(software( development| engineering)?|back.?end( development| engineering)?|programming|coding|web development|development|engineering|desenvolvimento( de software| backend| back.?end)?|programacao|engenharia de software|tecnologia|ti|it|backend development|server.?side( development)?|professional|total)$`)

// notTech are words that show the question is about something other than a
// technology ("years in a startup environment").
var notTech = regexp.MustCompile(`\b(environment|team|teams|industry|company|companies|startup|startups|role|position|customer|customers|client|clients|management|leadership|leading|people|remote|sector|setor|ambiente|empresa|empresas|lideranca|gestao|equipe|time|times|area|field|domain|business|negocio|sales|vendas|fintech|bank|banking|banco|ecommerce|e-commerce|saas|b2b|b2c|product|produto|agency|agencia|consulting|consultoria)\b`)

// splitTech splits "Go or Rust", "Go/Python", "Go and Kubernetes" into terms.
// all is true when every term is required ("and").
func splitTech(s string) (terms []string, all bool) {
	s = strings.TrimSpace(s)
	s = strings.TrimSuffix(s, "?")
	for _, pre := range []string{"the ", "a ", "an ", "o ", "a linguagem ", "linguagem ", "the language ", "tecnologias como ", "technologies like ", "tools like ", "ferramentas como "} {
		s = strings.TrimPrefix(s, pre)
	}
	for _, suf := range []string{" language", " programming language", " development", " (golang)", " ecosystem", " in production", " em producao", " professionally", " profissionalmente"} {
		s = strings.TrimSuffix(s, suf)
	}
	s = strings.TrimSpace(strings.Trim(s, ".,;: "))
	if regexp.MustCompile(`\b(and|e)\b|&`).MatchString(s) && !regexp.MustCompile(`\b(or|ou)\b|/`).MatchString(s) {
		all = true
	}
	for _, t := range regexp.MustCompile(`\s*(?:,|/|&|\bor\b|\bou\b|\band\b|\be\b)\s*`).Split(s, -1) {
		t = strings.TrimSpace(t)
		if t != "" {
			terms = append(terms, t)
		}
	}
	return terms, all
}

// techKnown reports whether every term is a profile skill or looks like a
// technology name (short, no business words).
func techKnown(p *profile.Profile, terms []string) bool {
	if len(terms) == 0 {
		return false
	}
	for _, t := range terms {
		if _, ok := canonical(p, t); ok {
			continue
		}
		if notTech.MatchString(Fold(t)) || len(strings.Fields(t)) > 3 {
			return false
		}
	}
	return true
}
