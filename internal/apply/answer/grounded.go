package answer

import (
	"regexp"
	"strings"

	"github.com/victorcamposr/jobpilot/internal/profile"
)

// asksExperience shows a question is about experience, not about any other
// number of years ("age in years") or any other "have you ...".
var asksExperience = regexp.MustCompile(`\bexperien|\bworked as\b|\bworking as\b|\btrabalh\w* como\b|\batu\w* como\b|\bhow long have you\b|\bha quanto tempo\b`)

var wordRe = regexp.MustCompile(`[a-z0-9+#]+(?:\.[a-z0-9]+)*`)

// stopWords carry no meaning of their own in "experience with X".
var stopWords = map[string]bool{}

func init() {
	for _, w := range strings.Fields(`a an the of in on with and or as at to for by from any some our your this that these those its it
		de da do das dos em com como um uma uns umas para por no na nos nas e ou o os
		experience experiences experienced experiencia experiencias previous prior previa previo professional professionally
		profissional working work worked trabalho trabalhar using usando use used hands real world production producao
		years year anos ano solid strong deep good basic advanced proven knowledge conhecimento conhecimentos skills skill
		other others similar related relevant tools tool system systems sistema sistemas technologies technology tecnologia
		tecnologias based level nivel etc like such modern large scale high`) {
		stopWords[w] = true
	}
}

// devRole are the words of a generic software role: a profile with any
// developer title backs them.
var devRole = map[string]bool{
	"developer": true, "engineer": true, "programmer": true, "software": true, "dev": true,
	"desenvolvedor": true, "desenvolvedora": true, "engenheiro": true, "engenheira": true, "programador": true,
	"programadora": true, "backend": true, "back": true, "end": true,
}

// contentWords returns the words of a phrase that say what it is about.
func contentWords(phrase string) []string {
	var out []string
	for _, w := range wordRe.FindAllString(strings.ReplaceAll(Fold(phrase), "-", ""), -1) {
		if !stopWords[w] {
			out = append(out, w)
		}
	}
	return out
}

// profileWords is every word the profile states: summary, headline, roles,
// companies, facts, projects, skills, education and languages, folded, with
// and without hyphens.
func profileWords(p *profile.Profile) map[string]bool {
	var b strings.Builder
	add := func(ss ...string) {
		for _, s := range ss {
			b.WriteString(s)
			b.WriteByte('\n')
		}
	}
	add(p.Headline)
	add(p.Summary...)
	for _, s := range p.Skills {
		add(s.Name)
		add(s.Aliases...)
	}
	for _, e := range p.Experience {
		add(e.Company, e.Title, e.TitleEN, e.SummaryLine)
		for _, f := range e.Facts {
			add(f.Text)
		}
	}
	for _, pr := range p.Projects {
		add(pr.Name, pr.NameEN)
		add(pr.Stack...)
		for _, f := range pr.Facts {
			add(f.Text)
		}
	}
	for _, ed := range p.Education {
		add(ed.Course, ed.CourseEN, ed.Institution)
	}
	for _, l := range p.Languages {
		add(l.Name, l.NameEN)
	}
	text := Fold(b.String())
	words := map[string]bool{}
	for _, t := range []string{text, strings.ReplaceAll(text, "-", ""), strings.ReplaceAll(text, "-", " ")} {
		for _, w := range wordRe.FindAllString(t, -1) {
			words[w] = true
		}
	}
	return words
}

// stated reports whether the profile has the word (or its plural), or, for
// a word of six letters or more, a word sharing its first six ("integration"
// / "integrações", "distributed" / "distribuído"), so a fact written in the
// other language still counts. Short words match whole: "java" is not
// "javascript".
func stated(words map[string]bool, w string) bool {
	if words[w] || words[w+"s"] || words[strings.TrimSuffix(w, "s")] {
		return true
	}
	if len(w) < 6 {
		return false
	}
	pre := w[:6]
	for pw := range words {
		if strings.HasPrefix(pw, pre) {
			return true
		}
	}
	return false
}

// backed reports whether anything in the profile may support experience
// with a thing that is not a profile skill: any content word of it appears
// in the profile. A phrase with no content word counts as backed (no way to
// tell). Backed is not proof: it only means "no" would not be safe.
func backed(p *profile.Profile, thing string) bool {
	ws := contentWords(thing)
	if len(ws) == 0 {
		return true
	}
	words := profileWords(p)
	for _, w := range ws {
		if stated(words, w) {
			return true
		}
	}
	return false
}

// roleBacked reports whether the profile may support experience as a role:
// every content word appears in it, the words of a software role counting
// as present when any role title is a developer one. "Financial analyst"
// is not backed by a "support analyst" title; "software engineer" is backed
// by a "developer" title.
func roleBacked(p *profile.Profile, role string) bool {
	ws := contentWords(role)
	if len(ws) == 0 {
		return true
	}
	words := profileWords(p)
	dev := false
	for _, e := range p.Experience {
		t := Fold(e.Title + " " + e.TitleEN)
		if strings.Contains(t, "developer") || strings.Contains(t, "desenvolvedor") || strings.Contains(t, "engineer") || strings.Contains(t, "engenheir") || strings.Contains(t, "programador") {
			dev = true
		}
	}
	for _, w := range ws {
		if dev && devRole[w] {
			continue
		}
		if !stated(words, w) {
			return false
		}
	}
	return true
}
