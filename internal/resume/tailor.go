package resume

import (
	"context"
	"sort"
	"strconv"
	"strings"

	"github.com/victorcamposr/jobpilot/internal/llm"
	"github.com/victorcamposr/jobpilot/internal/match"
	"github.com/victorcamposr/jobpilot/internal/profile"
	"github.com/victorcamposr/jobpilot/internal/source"
)

// Options of Tailor.
type Options struct {
	// Lang forces the language; empty detects it from the job text.
	Lang Lang
	// LLM rephrases the selected facts; nil keeps the original texts.
	LLM llm.Provider
}

// How many bullets each part of the resume keeps, most relevant first.
const (
	maxBulletsCurrent = 4 // the most recent role
	maxBulletsPast    = 2 // older roles
	maxBulletsProject = 4
	minBullets        = 2 // kept even when no fact matches the job
	maxProjects       = 3
	maxSummary        = 3
)

// tailor holds what one Tailor call computes once.
type tailor struct {
	p       *profile.Profile
	job     source.Job
	vocab   *match.Vocab
	val     *Validator
	weights map[string]float64 // job term -> weight of its best section
	rank    map[string]int     // fact id -> position in relevance order
	score   map[string]float64 // fact id -> relevance
}

// Tailor builds a resume for one job from the profile. It never fails on the
// LLM: a provider error or an unusable answer leaves the deterministic
// resume in place, with a note.
func Tailor(ctx context.Context, job source.Job, p *profile.Profile, opts Options) (*Doc, error) {
	vocab := match.NewVocab(p)
	t := &tailor{
		p: p, job: job, vocab: vocab, val: NewValidator(p, vocab),
		weights: map[string]float64{}, rank: map[string]int{}, score: map[string]float64{},
	}
	res := match.New(p, nil).Evaluate(job)

	doc := &Doc{
		Lang: opts.Lang, Name: p.Name, Headline: p.Headline, Location: p.Location, Email: p.Email,
		Phone: p.Phone, LinkedIn: p.LinkedIn, GitHub: p.GitHub, Mode: "deterministic", Gaps: res.GapTerms(),
	}
	if doc.Lang == "" {
		doc.Lang = DetectLang(job.Title + "\n" + job.Description)
	}
	for _, h := range res.Hits {
		t.weights[h.Term] = h.Weight
		doc.JobTerms = append(doc.JobTerms, h.Term)
	}
	t.rankFacts()
	t.build(doc)

	profileLang := t.profileLang()
	if opts.LLM != nil {
		if err := t.rewrite(ctx, doc, opts.LLM); err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			doc.Notes = append(doc.Notes, "LLM rewrite failed, deterministic resume kept: "+err.Error())
		} else {
			doc.Mode = "llm"
		}
	}
	if doc.Lang != profileLang {
		kept := 0
		for _, b := range doc.allBullets() {
			if b.Original {
				kept++
			}
		}
		switch {
		case doc.Mode == "deterministic":
			doc.Notes = append(doc.Notes, "the job is in "+langName(doc.Lang)+"; the deterministic mode keeps the profile text in "+langName(profileLang)+" (headings are in "+langName(doc.Lang)+")")
		case kept > 0:
			doc.Notes = append(doc.Notes, strconv.Itoa(kept)+" sentences kept in "+langName(profileLang)+" (original fact text)")
		}
	}
	return doc, nil
}

func langName(l Lang) string {
	if l == PT {
		return "Portuguese"
	}
	return "English"
}

func (d *Doc) allBullets() []Bullet {
	out := append([]Bullet(nil), d.Summary...)
	for _, e := range append(append([]Entry(nil), d.Experience...), d.Projects...) {
		out = append(out, e.Bullets...)
	}
	return out
}

// profileLang guesses the language the facts are written in.
func (t *tailor) profileLang() Lang {
	var b strings.Builder
	for _, f := range t.p.Facts() {
		b.WriteString(f.Text + "\n")
	}
	return DetectLang(b.String())
}

// factTerms returns the vocabulary terms a fact covers: its skills and the
// technologies its text names.
func (t *tailor) factTerms(f profile.Fact) map[string]bool {
	out := map[string]bool{}
	for _, sk := range f.Skills {
		if vt, ok := t.vocab.ForSkill(sk); ok {
			out[vt.Name] = true
		}
	}
	for _, vt := range t.vocab.FindProse(f.Text) {
		out[vt.Name] = true
	}
	return out
}

// rankFacts scores every fact by the weight of the job terms it covers and
// orders them, file order breaking ties.
func (t *tailor) rankFacts() {
	facts := t.p.Facts()
	for _, f := range facts {
		for term := range t.factTerms(f) {
			t.score[f.ID] += t.weights[term]
		}
	}
	order := make([]profile.Fact, len(facts))
	copy(order, facts)
	sort.SliceStable(order, func(a, b int) bool { return t.score[order[a].ID] > t.score[order[b].ID] })
	for i, f := range order {
		t.rank[f.ID] = i
	}
}

// pick returns up to max facts in relevance order; facts that match nothing
// are kept only to reach minBullets.
func (t *tailor) pick(facts []profile.Fact, max int) []profile.Fact {
	sorted := make([]profile.Fact, len(facts))
	copy(sorted, facts)
	sort.SliceStable(sorted, func(a, b int) bool { return t.rank[sorted[a].ID] < t.rank[sorted[b].ID] })
	var out []profile.Fact
	for _, f := range sorted {
		if len(out) >= max {
			break
		}
		if t.score[f.ID] > 0 || len(out) < minBullets {
			out = append(out, f)
		}
	}
	return out
}

func originals(facts []profile.Fact) []Bullet {
	out := make([]Bullet, len(facts))
	for i, f := range facts {
		out[i] = Bullet{Text: f.Text, FactIDs: []string{f.ID}, Original: true}
	}
	return out
}

// build fills the deterministic resume.
func (t *tailor) build(doc *Doc) {
	p := t.p

	// Summary: the profile's summary facts, most relevant first.
	ids := p.Summary
	if len(ids) == 0 {
		for _, f := range p.Facts() {
			ids = append(ids, f.ID)
		}
	}
	byID := map[string]profile.Fact{}
	for _, f := range p.Facts() {
		byID[f.ID] = f
	}
	var sum []profile.Fact
	for _, id := range ids {
		if f, ok := byID[id]; ok {
			sum = append(sum, f)
		}
	}
	sort.SliceStable(sum, func(a, b int) bool { return t.rank[sum[a].ID] < t.rank[sum[b].ID] })
	if len(sum) > maxSummary {
		sum = sum[:maxSummary]
	}
	doc.Summary = originals(sum)

	// Skills: categories by relevance, the job's skills first in each.
	type group struct {
		label  string
		skills []profile.Skill
		weight float64
	}
	var groups []*group
	byLabel := map[string]*group{}
	skillWeight := func(s profile.Skill) float64 {
		if vt, ok := t.vocab.ForSkill(s.Name); ok {
			return t.weights[vt.Name]
		}
		return 0
	}
	for _, s := range p.Skills {
		if s.Evidence == profile.EvidenceStudying {
			if skillWeight(s) > 0 {
				doc.Studying = append(doc.Studying, s.Name)
			}
			continue
		}
		label := categoryLabel(s.Category, doc.Lang)
		g, ok := byLabel[label]
		if !ok {
			g = &group{label: label}
			byLabel[label] = g
			groups = append(groups, g)
		}
		g.skills = append(g.skills, s)
		g.weight += skillWeight(s)
	}
	sort.SliceStable(groups, func(a, b int) bool { return groups[a].weight > groups[b].weight })
	for _, g := range groups {
		sort.SliceStable(g.skills, func(a, b int) bool { return skillWeight(g.skills[a]) > skillWeight(g.skills[b]) })
		sg := SkillGroup{Label: g.label}
		for _, s := range g.skills {
			sg.Skills = append(sg.Skills, s.Name)
		}
		doc.Skills = append(doc.Skills, sg)
	}

	// Experience: every role, in profile order, with its best facts.
	for i, e := range p.Experience {
		max := maxBulletsPast
		if i == 0 {
			max = maxBulletsCurrent
		}
		doc.Experience = append(doc.Experience, Entry{
			ID: e.ID, Title: e.Title, Org: e.Company, Start: e.Start, End: e.End, Line: e.SummaryLine,
			Bullets: originals(t.pick(e.Facts, max)),
		})
	}

	// Projects: the ones that match the job, best first, at least one.
	type proj struct {
		pr    profile.Project
		score float64
	}
	var projs []proj
	for _, pr := range p.Projects {
		s := 0.0
		for _, f := range pr.Facts {
			s += t.score[f.ID]
		}
		projs = append(projs, proj{pr, s})
	}
	sort.SliceStable(projs, func(a, b int) bool { return projs[a].score > projs[b].score })
	for i, x := range projs {
		if i >= maxProjects || (i > 0 && x.score == 0) {
			break
		}
		doc.Projects = append(doc.Projects, Entry{
			ID: x.pr.ID, Title: x.pr.Name, Org: strings.Join(x.pr.Stack, ", "), URL: x.pr.URL,
			Start: x.pr.Start, End: x.pr.End, Bullets: originals(t.pick(x.pr.Facts, maxBulletsProject)),
		})
	}

	for _, ed := range p.Education {
		doc.Education = append(doc.Education, EducationLine{
			Course: ed.Course, Institution: ed.Institution, Start: ed.Start, End: ed.End, Status: statusLabel(ed.Status, doc.Lang),
		})
	}
	for _, l := range p.Languages {
		s := l.Name
		if l.Level != "" {
			s += " (" + l.Level + ")"
		}
		doc.Languages = append(doc.Languages, s)
	}
}
