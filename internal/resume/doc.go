// Package resume builds a resume tailored to one job from the facts of the
// profile, checks every generated sentence against those facts, renders it to
// HTML, PDF and DOCX and lints what an applicant tracking system would read.
//
// The truth rule: a bullet only ever says what the facts it cites say. The
// deterministic mode selects and reorders the original fact texts; the LLM
// mode rephrases them, and the validator replaces any rephrased bullet it
// cannot trace back to its facts with the original text.
package resume

import (
	"fmt"
	"slices"
	"strings"

	"github.com/victorcamposr/jobpilot/internal/match"
)

// Lang is the language of the resume.
type Lang string

const (
	PT Lang = "pt"
	EN Lang = "en"
)

// ParseLang accepts "pt", "en" or "" (detect from the job).
func ParseLang(s string) (Lang, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "":
		return "", nil
	case "pt", "pt-br", "portuguese":
		return PT, nil
	case "en", "english":
		return EN, nil
	}
	return "", fmt.Errorf("unknown language %q (want pt or en)", s)
}

// Bullet is one sentence of the resume and the facts it came from.
type Bullet struct {
	Text    string   `json:"text"`
	FactIDs []string `json:"fact_ids"`
	// Original is true when Text is the fact text as written in the profile.
	Original bool `json:"original,omitempty"`
	// skillsLine marks the summary sentence that names the job's terms.
	skillsLine bool
	// pinned marks a bullet that restates a pinned fact: the page fit cuts
	// it last.
	pinned bool
	// achievement marks the summary sentence that restates the pinned
	// achievement (see tailor.achievement); it stays even though its
	// bullet says the same.
	achievement bool
}

// Entry is a role or a project.
type Entry struct {
	ID    string
	Title string // role title, or project name
	Org   string // company, or the project's stack
	URL   string
	Start string // YYYY-MM
	End   string // YYYY-MM, empty: current
	Line  string // one-line description (summary_line)
	// Bullets in order of relevance to the job.
	Bullets []Bullet
}

// SkillGroup is one line of the skills section.
type SkillGroup struct {
	Label  string
	Skills []string
	// Matched is how many of the first Skills the job names; the rest can
	// go when the resume must shrink to one page.
	Matched int
	// Learning is how many of the last Skills are studying skills the job
	// asks for (see Doc.Studying): no bullet backs them, and neither the
	// page fit nor pruneSkills takes them off.
	Learning int
	// backing[i] lists the facts that back Skills[i] (they list the skill
	// or name it); nil for a group built by hand. See pruneSkills.
	backing [][]string
	// spare are the category's other work and project skills, in the
	// group's order, with their backing: pruneSkills tops a group left with
	// one skill up to minGroupSkills from them. filled lists the ones it
	// added, which no printed bullet backs.
	spare        []string
	spareBacking [][]string
	filled       []string
	// core marks a core category (see coreCategoryRank): the page fit
	// trims its tail but never drops the whole line.
	core bool
}

// coreCategoryRank orders the categories every resume shows first, job or
// not: the languages, then APIs and integration. 0 for the others.
func coreCategoryRank(cat string) int {
	switch strings.ToLower(strings.TrimSpace(cat)) {
	case "language", "languages":
		return 1
	case "api", "apis":
		return 2
	}
	return 0
}

// minGroupSkills is the fewest skills a line of the skills section lists:
// "Bancos de dados: MariaDB" reads as a weak line. A group left with fewer
// takes skills of its category from the profile (spare) or, without them,
// joins the group before it.
const minGroupSkills = 2

// EducationLine is one course.
type EducationLine struct {
	Course, Institution, Start, End, Status string
}

// Rejection is a generated sentence the validator refused.
type Rejection struct {
	Where   string   `json:"where"`
	Text    string   `json:"text"`
	FactIDs []string `json:"fact_ids"`
	Reason  string   `json:"reason"`
}

// Doc is a tailored resume plus what the report needs to explain it.
type Doc struct {
	Lang     Lang
	Name     string
	Headline string
	Location string
	Email    string
	Phone    string
	LinkedIn string
	GitHub   string

	Summary []Bullet
	Skills  []SkillGroup
	// Studying lists the studying skills the job asks for, in job order
	// and at most maxStudying. They print at the end of their category's
	// skill group with no label, so an ATS finds the word; never in the
	// headline, the summary or a bullet (validator and lint refuse them
	// there). report.md lists them as listed in skills with no bullet.
	Studying   []string
	Experience []Entry
	Projects   []Entry
	Education  []EducationLine
	Languages  []string

	// Title is the document title (HTML, PDF and DOCX metadata).
	Title string

	// Mode is "deterministic" or "llm".
	Mode string
	// Terms are the job's technologies in the order the job names them.
	Terms []JobTerm
	// JobTerms are the technologies recognized in the job, most weighted
	// first; Gaps are the ones the profile lacks.
	JobTerms   []string
	Gaps       []string
	Rejections []Rejection
	Notes      []string

	vocab *match.Vocab
	// jobWeight maps a fact id to the job terms it covers and their
	// weight; the page fit cuts first the bullet that loses the least of
	// them (see dropLeast).
	jobWeight map[string]map[string]float64
}

// skillLineChars is about how many characters of a skills line fit across
// the page, used to guess where a line wraps.
const skillLineChars = 110

// maxStudying caps how many studying skills the skills section lists.
const maxStudying = 5

func (g SkillGroup) lines() int {
	n := len([]rune(g.Label + ": " + strings.Join(g.Skills, ", ")))
	return (n + skillLineChars - 1) / skillLineChars
}

// trimSkills takes one printed line off the skills section: from the least
// relevant category on, it drops the skills the job does not name from the
// end of a wrapped line until the line is one shorter, or drops a whole
// category the job does not name. It reports whether it changed anything.
func (d *Doc) trimSkills() bool {
	for i := len(d.Skills) - 1; i >= 0; i-- {
		g := &d.Skills[i]
		if g.Matched == 0 && g.Learning == 0 && !g.core {
			d.Skills = append(d.Skills[:i], d.Skills[i+1:]...)
			return true
		}
		// The droppable skills sit between the matched ones and the
		// studying ones at the end.
		before := g.lines()
		if before < 2 || len(g.Skills)-g.Learning == g.Matched {
			continue
		}
		for len(g.Skills)-g.Learning > g.Matched && g.lines() == before {
			k := len(g.Skills) - g.Learning - 1
			if i := slices.Index(g.spare, g.Skills[k]); i >= 0 {
				g.spare = slices.Delete(g.spare, i, i+1)
				g.spareBacking = slices.Delete(g.spareBacking, i, i+1)
			}
			g.Skills = slices.Delete(g.Skills, k, k+1)
			if g.backing != nil {
				g.backing = slices.Delete(g.backing, k, k+1)
			}
		}
		return true
	}
	return false
}

// Shrink makes the resume shorter by one step of a level and reports
// whether it changed anything. Level 1 takes one line off the skills
// section (see trimSkills); call it again while the page spills, it reports
// false once only the job's skills are left. Level 2 goes in steps too, the
// current role last: 1 bullet for older roles, 3 per project and 2 projects;
// then 1 bullet for the second project; then 3 for the current role. Level 3
// keeps 2 bullets for the current role and for the one project left. Bullets
// of pinned facts are cut last.
func (d *Doc) Shrink(level int) bool {
	type limits struct{ current, past, first, second, projects int }
	var steps []limits
	switch level {
	case 1:
		return d.trimSkills()
	case 2:
		steps = []limits{
			{maxBulletsCurrent, 1, 3, 3, 2},
			{maxBulletsCurrent, 1, 3, 1, 2},
			{3, 1, 3, 1, 2},
		}
	case 3:
		steps = []limits{{2, 1, 2, 1, 1}}
	}
	for _, l := range steps {
		changed := false
		cut := func(e *Entry, n int) {
			for len(e.Bullets) > n {
				e.Bullets, changed = d.dropLeast(e), true
			}
		}
		for i := range d.Experience {
			if i == 0 {
				cut(&d.Experience[i], l.current)
			} else {
				cut(&d.Experience[i], l.past)
			}
		}
		for i := range d.Projects {
			if i == 0 {
				cut(&d.Projects[i], l.first)
			} else {
				cut(&d.Projects[i], l.second)
			}
		}
		if len(d.Projects) > l.projects {
			d.Projects, changed = d.Projects[:l.projects], true
		}
		if changed {
			d.pruneSkills()
			return true
		}
	}
	return false
}

// pruneSkills drops from the skills section every skill no printed bullet
// backs: a skill is listed only while a bullet of the experience or of a
// shown project restates a fact that lists or names it. It runs again after
// every cut of bullets or projects, and returns the skills it dropped. A
// group left with one skill is topped up, or merged (see minGroupSkills).
func (d *Doc) pruneSkills() []string {
	printed := map[string]bool{}
	for _, e := range append(append([]Entry(nil), d.Experience...), d.Projects...) {
		for _, b := range e.Bullets {
			for _, id := range b.FactIDs {
				printed[id] = true
			}
		}
	}
	var dropped []string
	var groups []SkillGroup
	for _, g := range d.Skills {
		if g.backing == nil {
			groups = append(groups, g)
			continue
		}
		ng := SkillGroup{Label: g.Label, Learning: g.Learning, core: g.core}
		var learning []string
		for i, s := range g.Skills {
			ids := g.backing[i]
			if i >= len(g.Skills)-g.Learning {
				learning = append(learning, s)
				continue
			}
			if !slices.ContainsFunc(ids, func(id string) bool { return printed[id] }) {
				if !slices.Contains(g.filled, s) {
					dropped = append(dropped, s)
				}
				ng.spare = append(ng.spare, s)
				ng.spareBacking = append(ng.spareBacking, ids)
				continue
			}
			ng.Skills = append(ng.Skills, s)
			ng.backing = append(ng.backing, ids)
			if i < g.Matched {
				ng.Matched++
			}
		}
		for i, s := range g.spare {
			if !slices.Contains(ng.spare, s) && !slices.Contains(g.Skills, s) {
				ng.spare = append(ng.spare, s)
				ng.spareBacking = append(ng.spareBacking, g.spareBacking[i])
			}
		}
		if len(ng.Skills) == 0 && len(learning) == 0 {
			continue
		}
		// A lone skill takes the category's spare skills, the ones this
		// pass dropped included.
		for k := 0; len(ng.Skills)+len(learning) < minGroupSkills && k < len(ng.spare); k++ {
			s := ng.spare[k]
			ng.Skills = append(ng.Skills, s)
			ng.backing = append(ng.backing, ng.spareBacking[k])
			ng.filled = append(ng.filled, s)
			dropped = slices.DeleteFunc(dropped, func(x string) bool { return x == s })
		}
		for _, s := range learning {
			ng.Skills = append(ng.Skills, s)
			ng.backing = append(ng.backing, nil)
		}
		groups = append(groups, ng)
	}
	d.Skills = mergeLoneGroups(groups, d.Lang)
	return dropped
}

// mergeLoneGroups fuses the groups left with a single skill: together in
// one last group, "Outros" ("Other"), when there are two or more of them;
// a single one joins the group before it (the first one, the next). A skill
// keeps its kind in the group it joins: matched ones after the matched ones,
// studying ones at the end.
func mergeLoneGroups(groups []SkillGroup, lang Lang) []SkillGroup {
	lone := func(g SkillGroup) bool { return g.backing != nil && len(g.Skills) < minGroupSkills }
	n := 0
	for _, g := range groups {
		if lone(g) {
			n++
		}
	}
	if n == 0 || len(groups) < 2 {
		return groups
	}
	join := func(into *SkillGroup, g SkillGroup) {
		into.Skills = slices.Clone(into.Skills)
		into.backing = slices.Clone(into.backing)
		for k, s := range g.Skills {
			b := g.backing[k]
			switch {
			case k >= len(g.Skills)-g.Learning:
				into.Skills = append(into.Skills, s)
				into.backing = append(into.backing, b)
				into.Learning++
			case k < g.Matched:
				into.Skills = slices.Insert(into.Skills, into.Matched, s)
				into.backing = slices.Insert(into.backing, into.Matched, b)
				into.Matched++
			default:
				at := len(into.Skills) - into.Learning
				into.Skills = slices.Insert(into.Skills, at, s)
				into.backing = slices.Insert(into.backing, at, b)
			}
		}
		into.filled = append(slices.Clone(into.filled), g.filled...)
	}
	if n >= 2 {
		other := SkillGroup{Label: "Outros", backing: [][]string{}}
		if lang == EN {
			other.Label = "Other"
		}
		var out []SkillGroup
		for _, g := range groups {
			if lone(g) {
				join(&other, g)
			} else {
				out = append(out, g)
			}
		}
		return append(out, other)
	}
	for i, g := range groups {
		if !lone(g) {
			continue
		}
		j := i - 1
		if j < 0 {
			j = 1
		}
		if groups[j].backing == nil {
			return groups
		}
		into := groups[j]
		join(&into, g)
		out := slices.Clone(groups)
		out[j] = into
		return slices.Delete(out, i, i+1)
	}
	return groups
}

// dropLeast removes from an entry the bullet whose cut loses the least of
// the job: the summed weight of the job terms its facts cover that no other
// printed bullet covers. Pinned bullets go last; ties drop the later bullet,
// the less relevant one. Without job weights it drops the last bullet.
func (d *Doc) dropLeast(e *Entry) []Bullet {
	if d.jobWeight == nil {
		return dropLast(e.Bullets)
	}
	others := func(skip *Bullet) map[string]bool {
		m := map[string]bool{}
		for _, list := range [][]Entry{d.Experience, d.Projects} {
			for i := range list {
				for j := range list[i].Bullets {
					b := &list[i].Bullets[j]
					if b == skip {
						continue
					}
					for _, id := range b.FactIDs {
						for term := range d.jobWeight[id] {
							m[term] = true
						}
					}
				}
			}
		}
		return m
	}
	loss := func(b *Bullet) float64 {
		covered := others(b)
		seen := map[string]bool{}
		var w float64
		for _, id := range b.FactIDs {
			for term, tw := range d.jobWeight[id] {
				if !covered[term] && !seen[term] {
					seen[term] = true
					w += tw
				}
			}
		}
		return w
	}
	pick, best, allPinned := -1, 0.0, true
	for i := range e.Bullets {
		if !e.Bullets[i].pinned {
			allPinned = false
		}
	}
	for i := range e.Bullets {
		b := &e.Bullets[i]
		if b.pinned && !allPinned {
			continue
		}
		if l := loss(b); pick < 0 || l <= best {
			pick, best = i, l
		}
	}
	return append(e.Bullets[:pick:pick], e.Bullets[pick+1:]...)
}

// dropLast removes the last bullet that is not pinned, or the last one when
// all are pinned.
func dropLast(bs []Bullet) []Bullet {
	i := len(bs) - 1
	for j := len(bs) - 1; j >= 0; j-- {
		if !bs[j].pinned {
			i = j
			break
		}
	}
	return append(bs[:i:i], bs[i+1:]...)
}

// Contact returns the contact items in display order, empty ones dropped.
// Each one but the location carries its label in text ("Telefone: ...",
// "E-mail: ..."), so a reader and an ATS parser both tell them apart.
func (d *Doc) Contact() []string {
	l := labels[d.Lang]
	var out []string
	for _, c := range [][2]string{{"", d.Location}, {l.phone, d.Phone}, {l.email, d.Email}, {"LinkedIn", d.LinkedIn}, {"GitHub", d.GitHub}} {
		if v := strings.TrimSpace(c[1]); v != "" {
			if c[0] != "" {
				v = c[0] + ": " + v
			}
			out = append(out, v)
		}
	}
	return out
}

// Headings returns the section headings of the document, in order.
func (d *Doc) Headings() []string {
	t := labels[d.Lang]
	var out []string
	add := func(ok bool, h string) {
		if ok {
			out = append(out, h)
		}
	}
	add(len(d.Summary) > 0, t.summary)
	add(len(d.Skills) > 0, t.skills)
	add(len(d.Experience) > 0, t.experience)
	add(len(d.Projects) > 0, t.projects)
	add(len(d.Education) > 0, t.education)
	add(len(d.Languages) > 0, t.languages)
	return out
}

// DateRange formats an entry's dates as MM/YYYY.
func (d *Doc) DateRange(start, end string) string {
	t := labels[d.Lang]
	e := t.present
	if end != "" {
		e = Month(end)
	}
	return Month(start) + t.dateSep + e
}

// Month turns YYYY-MM into MM/YYYY.
func Month(ym string) string {
	if len(ym) == 7 && ym[4] == '-' {
		return ym[5:] + "/" + ym[:4]
	}
	return ym
}

type labelSet struct {
	summary, skills, experience, projects, education, languages string
	present, dateSep, resume                                    string
	phone, email                                                string
}

var labels = map[Lang]labelSet{
	PT: {
		summary: "Resumo Profissional", skills: "Competências Técnicas", experience: "Experiência Profissional",
		projects: "Projetos", education: "Formação Acadêmica", languages: "Idiomas",
		present: "atual", dateSep: " a ", resume: "Currículo", phone: "Telefone", email: "E-mail",
	},
	EN: {
		summary: "Professional Summary", skills: "Technical Skills", experience: "Professional Experience",
		projects: "Projects", education: "Education", languages: "Languages",
		present: "present", dateSep: " - ", resume: "Resume", phone: "Phone", email: "Email",
	},
}

// categoryLabels names the skill categories; categories that share a label
// share a line.
var categoryLabels = map[string][2]string{ // [pt, en]
	"language":      {"Linguagens", "Programming languages"},
	"languages":     {"Linguagens", "Programming languages"},
	"api":           {"Integrações e APIs", "APIs and integration"},
	"apis":          {"Integrações e APIs", "APIs and integration"},
	"security":      {"Segurança", "Security"},
	"messaging":     {"Mensageria e eventos", "Messaging and events"},
	"data":          {"Bancos de dados", "Databases"},
	"databases":     {"Bancos de dados", "Databases"},
	"cloud":         {"Cloud e infraestrutura", "Cloud and infrastructure"},
	"infra":         {"Cloud e infraestrutura", "Cloud and infrastructure"},
	"observability": {"Observabilidade", "Observability"},
	"quality":       {"Qualidade", "Quality"},
	"architecture":  {"Arquitetura", "Architecture"},
}

func categoryLabel(cat string, lang Lang) string {
	if l, ok := categoryLabels[strings.ToLower(strings.TrimSpace(cat))]; ok {
		if lang == EN {
			return l[1]
		}
		return l[0]
	}
	if cat == "" {
		if lang == EN {
			return "Other"
		}
		return "Outras"
	}
	return strings.ToUpper(cat[:1]) + cat[1:]
}

var statusLabels = map[string][2]string{
	"completed":   {"concluído", "completed"},
	"concluído":   {"concluído", "completed"},
	"concluido":   {"concluído", "completed"},
	"in progress": {"em andamento", "in progress"},
	"cursando":    {"em andamento", "in progress"},
	"ongoing":     {"em andamento", "in progress"},
}

func statusLabel(s string, lang Lang) string {
	if l, ok := statusLabels[strings.ToLower(strings.TrimSpace(s))]; ok {
		if lang == EN {
			return l[1]
		}
		return l[0]
	}
	return s
}
