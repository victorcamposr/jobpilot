package resume

import (
	"context"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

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
	maxSummary        = 3 // sentences written by the model
	maxSummaryWords   = 70
	maxSummaryFacts   = 2 // fact sentences in the deterministic summary
	summaryTerms      = 5 // required terms the summary names, at most
	// minBackedPct is the share of the fact-backed required terms the
	// bullets must name before a second LLM pass is asked for.
	minBackedPct = 90
)

// tailor holds what one Tailor call computes once.
type tailor struct {
	p       *profile.Profile
	job     source.Job
	vocab   *match.Vocab
	val     *Validator
	weights map[string]float64 // job term -> weight of its best section
	forms   map[string]string  // job term -> the job's spelling
	rank    map[string]int     // fact id -> position in relevance order
	score   map[string]float64 // fact id -> relevance
	terms   map[string]map[string]bool
	lang    Lang
	leads   []profile.Skill // languages the headline leads with (leadLanguages)
	// ach is the pinned fact the summary names after its opening sentence
	// (achievementFact); ach.ID is empty when there is none.
	ach profile.Fact
}

// Tailor builds a resume for one job from the profile. It never fails on the
// LLM: a provider error or an unusable answer leaves the deterministic
// resume in place, with a note.
func Tailor(ctx context.Context, job source.Job, p *profile.Profile, opts Options) (*Doc, error) {
	vocab := match.NewVocab(p)
	t := &tailor{
		p: p, job: job, vocab: vocab, val: NewValidator(p, vocab),
		weights: map[string]float64{}, forms: map[string]string{}, rank: map[string]int{},
		score: map[string]float64{}, terms: map[string]map[string]bool{},
	}
	res := match.New(p, nil).Evaluate(job)
	t.leads = leadLanguages(p, job)
	t.val.leads = t.leads
	t.ach, _ = achievementFact(p)

	doc := &Doc{
		Lang: opts.Lang, Name: p.Name, Location: p.Location, Email: p.Email,
		Phone: p.Phone, LinkedIn: p.LinkedIn, GitHub: p.GitHub, Mode: "deterministic", Gaps: res.GapTerms(),
		vocab: vocab,
	}
	if doc.Lang == "" {
		doc.Lang = DetectLang(job.Title + "\n" + job.Description)
	}
	t.lang = doc.Lang
	doc.Title = p.Name + " - " + labels[doc.Lang].resume
	for _, h := range res.Hits {
		t.weights[h.Term] = h.Weight
		doc.JobTerms = append(doc.JobTerms, h.Term)
	}
	doc.Terms = jobTerms(vocab, res.Hits, job.Title+"\n"+job.Description, p.Facts(), t.factTerms)
	for _, jt := range doc.Terms {
		t.forms[jt.Name] = jt.Form
	}
	t.rankFacts()
	t.build(doc)

	profileLang := t.profileLang()
	// foreign counts the sentences left in the profile's language when the
	// resume is in another one: a refused sentence falls back to the fact.
	foreign := func(d *Doc) int {
		if d.Lang == profileLang {
			return 0
		}
		n := 0
		for _, b := range d.allBullets() {
			if b.Original && !b.skillsLine {
				n++
			}
		}
		return n
	}
	if opts.LLM != nil {
		base := doc.clone()
		if err := t.rewrite(ctx, doc, opts.LLM, nil); err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			doc.Notes = append(doc.Notes, "LLM rewrite failed, deterministic resume kept: "+err.Error())
		} else {
			doc.Mode = "llm"
			// The bullets should name what the facts back; ask once more
			// for the terms they still miss, and keep the better pass.
			if c := doc.Coverage(); c.BackedPct() < minBackedPct {
				second := base.clone()
				if err := t.rewrite(ctx, second, opts.LLM, c.MissingInExperience); err == nil {
					second.Mode = "llm"
					before, after := c.BackedPct(), second.Coverage().BackedPct()
					note := "second LLM pass for " + strings.Join(c.MissingInExperience, ", ") +
						": bullets name " + strconv.Itoa(after) + "% of the backed terms (first pass " + strconv.Itoa(before) + "%)"
					tag := func(rs []Rejection, pass string) []Rejection {
						out := make([]Rejection, len(rs))
						for i, r := range rs {
							r.Where = pass + ": " + r.Where
							out[i] = r
						}
						return out
					}
					all := append(tag(doc.Rejections, "pass 1"), tag(second.Rejections, "pass 2")...)
					fb, fa := foreign(doc), foreign(second)
					if fa != fb {
						note += "; sentences left in " + langName(profileLang) + ": " + strconv.Itoa(fa) + " (first pass " + strconv.Itoa(fb) + ")"
					}
					if fa < fb || (fa == fb && after > before) {
						second.Notes = append(doc.Notes, note+"; kept the second pass")
						*doc = *second
					} else {
						doc.Notes = append(doc.Notes, note+"; kept the first pass")
					}
					doc.Rejections = all
				} else if ctx.Err() != nil {
					return nil, ctx.Err()
				} else {
					doc.Notes = append(doc.Notes, "second LLM pass failed: "+err.Error())
				}
			}
		}
	}
	if doc.Mode == "llm" && t.ach.ID != "" && !t.hasAchievement(doc) {
		// The rewrite left the achievement out: ask for that sentence
		// alone before falling back to the fact text.
		if err := t.askAchievement(ctx, doc, opts.LLM); err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			doc.Notes = append(doc.Notes, "LLM request for the achievement sentence failed: "+err.Error())
		}
	}
	t.dedupeSummary(doc)
	t.ensureSummaryTerms(doc)
	t.ensureOpening(doc)
	t.placeAchievement(doc)
	t.capSummary(doc)
	t.markPins(doc)
	doc.jobWeight = map[string]map[string]float64{}
	for _, f := range p.Facts() {
		for term := range t.factTerms(f) {
			if w := t.weights[term]; w > 0 && t.coverable(term) {
				if doc.jobWeight[f.ID] == nil {
					doc.jobWeight[f.ID] = map[string]float64{}
				}
				doc.jobWeight[f.ID][term] = w
			}
		}
	}
	if dropped := doc.pruneSkills(); len(dropped) > 0 {
		doc.Notes = append(doc.Notes, "skills left out, no printed bullet backs them: "+strings.Join(dropped, ", "))
	}
	doc.plainDoc()
	if doc.Lang != profileLang {
		kept := foreign(doc)
		switch {
		case doc.Mode == "deterministic":
			doc.Notes = append(doc.Notes, "the job is in "+langName(doc.Lang)+"; the deterministic mode keeps the fact texts in "+langName(profileLang)+" (headings, headline and the skills sentence are in "+langName(doc.Lang)+")")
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

// clone copies the doc deep enough for a second rewrite.
func (d *Doc) clone() *Doc {
	c := *d
	cp := func(bs []Bullet) []Bullet { return append([]Bullet(nil), bs...) }
	c.Summary = cp(d.Summary)
	c.Skills = append([]SkillGroup(nil), d.Skills...)
	c.Experience = append([]Entry(nil), d.Experience...)
	for i := range c.Experience {
		c.Experience[i].Bullets = cp(c.Experience[i].Bullets)
	}
	c.Projects = append([]Entry(nil), d.Projects...)
	for i := range c.Projects {
		c.Projects[i].Bullets = cp(c.Projects[i].Bullets)
	}
	c.Rejections = append([]Rejection(nil), d.Rejections...)
	c.Notes = append([]string(nil), d.Notes...)
	return &c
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
	if m, ok := t.terms[f.ID]; ok {
		return m
	}
	out := map[string]bool{}
	for _, sk := range f.Skills {
		if vt, ok := t.vocab.ForSkill(sk); ok {
			out[vt.Name] = true
		}
	}
	for _, vt := range t.vocab.FindProse(f.Text) {
		out[vt.Name] = true
	}
	t.terms[f.ID] = out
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

// pick returns up to max facts in relevance order. Pinned facts always go
// in and use the budget first (all of them, even past max); facts that
// match nothing are kept only to reach minBullets.
func (t *tailor) pick(facts []profile.Fact, max int) []profile.Fact {
	sorted := make([]profile.Fact, len(facts))
	copy(sorted, facts)
	sort.SliceStable(sorted, func(a, b int) bool { return t.rank[sorted[a].ID] < t.rank[sorted[b].ID] })
	var out []profile.Fact
	for _, f := range sorted {
		if f.Pin {
			out = append(out, f)
		}
	}
	for _, f := range sorted {
		if len(out) >= max {
			break
		}
		if !f.Pin && (t.score[f.ID] > 0 || len(out) < minBullets) {
			out = append(out, f)
		}
	}
	sort.SliceStable(out, func(a, b int) bool { return t.rank[out[a].ID] < t.rank[out[b].ID] })
	return out
}

func originals(facts []profile.Fact) []Bullet {
	out := make([]Bullet, len(facts))
	for i, f := range facts {
		out[i] = Bullet{Text: f.Text, FactIDs: []string{f.ID}, Original: true, pinned: f.Pin}
	}
	return out
}

// achievementFact is the pinned fact the summary names: the first pinned
// fact with a digit of the most recent role, else of the next most recent
// one. Project facts never qualify: the summary would have to call them a
// personal project.
func achievementFact(p *profile.Profile) (profile.Fact, bool) {
	roles := append([]profile.Experience(nil), p.Experience...)
	sort.SliceStable(roles, func(a, b int) bool {
		ea, eb := roles[a].End == "", roles[b].End == ""
		if ea != eb {
			return ea
		}
		return roles[a].Start > roles[b].Start
	})
	for _, e := range roles {
		for _, f := range e.Facts {
			if f.Pin && strings.ContainsAny(f.Text, "0123456789") {
				return f, true
			}
		}
	}
	return profile.Fact{}, false
}

// isAchievement reports whether a summary sentence restates the pinned
// achievement: it cites the fact and keeps one of its numbers.
func (t *tailor) isAchievement(b Bullet) bool {
	if b.achievement {
		return true
	}
	if t == nil || t.ach.ID == "" || !slices.Contains(b.FactIDs, t.ach.ID) {
		return false
	}
	have := numbers(t.ach.Text)
	for _, n := range numberList(b.Text) {
		if have[n] {
			return true
		}
	}
	return false
}

// secondAchievement returns the id of a pinned fact other than the
// achievement whose number a summary sentence repeats, or "": the summary
// names one numbered achievement at most.
func (t *tailor) secondAchievement(b Bullet) string {
	nums := numberList(b.Text)
	for _, id := range b.FactIDs {
		f := t.fact(id)
		if !f.Pin || f.ID == t.ach.ID {
			continue
		}
		have := numbers(f.Text)
		for _, n := range nums {
			if have[n] {
				return id
			}
		}
	}
	return ""
}

// placeAchievement puts the achievement sentence right after the opening
// sentence of the summary, adding the fact's own text when no sentence
// restates it. That text goes in as the facts are written, in the first
// person like the bullets, without a leading English "I" (withoutI); when a
// pronoun remains, the summary leaves the achievement to its bullet.
func (t *tailor) placeAchievement(doc *Doc) {
	if t.ach.ID == "" {
		return
	}
	idx := -1
	for i, b := range doc.Summary {
		if t.isAchievement(b) {
			idx = i
			break
		}
	}
	var a Bullet
	if idx < 0 {
		text, ok := withoutI(t.ach.Text)
		if !ok {
			doc.Notes = append(doc.Notes, "summary leaves out the pinned achievement "+t.ach.ID+": its fact text has a first-person pronoun; its bullet keeps it")
			return
		}
		a = Bullet{Text: text, FactIDs: []string{t.ach.ID}, Original: true}
		note := "summary names the pinned achievement with its fact text: " + t.ach.ID
		if text != strings.TrimSpace(t.ach.Text) {
			note += " (without the leading I: " + text + ")"
		}
		doc.Notes = append(doc.Notes, note)
	} else {
		a = doc.Summary[idx]
		doc.Summary = append(doc.Summary[:idx:idx], doc.Summary[idx+1:]...)
	}
	a.achievement = true
	at := min(1, len(doc.Summary))
	doc.Summary = slices.Insert(doc.Summary, at, a)
}

// coverable reports whether the profile has a job term from work or a
// project (a studying skill backs no bullet).
func (t *tailor) coverable(term string) bool {
	vt, ok := t.vocab.Term(term)
	return ok && vt.Skill != nil && (vt.Skill.Evidence == profile.EvidenceWork || vt.Skill.Evidence == profile.EvidenceProject)
}

// markPins flags the bullets of pinned facts, so the page fit cuts them
// last.
func (t *tailor) markPins(doc *Doc) {
	for _, list := range [][]Entry{doc.Experience, doc.Projects} {
		for i := range list {
			for j := range list[i].Bullets {
				b := &list[i].Bullets[j]
				for _, id := range b.FactIDs {
					if t.fact(id).Pin {
						b.pinned = true
					}
				}
			}
		}
	}
}

// jobForm is the job's spelling of a skill, or "" when the job does not
// name it.
func (t *tailor) jobForm(s profile.Skill) string {
	if vt, ok := t.vocab.ForSkill(s.Name); ok {
		return t.forms[vt.Name]
	}
	return ""
}

// skill display name for this job.
func (t *tailor) display(s profile.Skill) string {
	return displayName(s, t.jobForm(s), t.lang)
}

// factCount counts the facts that list a skill.
func (t *tailor) factCount(s profile.Skill) int {
	n := 0
	for _, f := range t.p.Facts() {
		for _, sk := range f.Skills {
			if isSkillForm(&s, sk) {
				n++
				break
			}
		}
	}
	return n
}

// build fills the deterministic resume.
func (t *tailor) build(doc *Doc) {
	p := t.p
	byID := map[string]profile.Fact{}
	for _, f := range p.Facts() {
		byID[f.ID] = f
	}
	doc.Headline = t.headline(doc)

	// Skills: categories by relevance; in each, the job's skills first in
	// the order the job names them, written the way the job writes them,
	// then the other work and project skills, work first and the ones more
	// facts list first. The page fit trims the tail (Doc.Shrink).
	type group struct {
		label    string
		skills   []profile.Skill
		learning []profile.Skill // studying skills the job asks for, in job order
		weight   float64
		core     int // coreCategoryRank: 0 for the others
	}
	var groups []*group
	byLabel := map[string]*group{}
	pos := map[string]int{}
	for _, jt := range doc.Terms {
		pos[jt.Name] = jt.Pos + 1
	}
	jobText := t.job.Title + "\n" + strings.Join(t.job.Tags, "\n") + "\n" + t.job.Description
	jobPos := func(s profile.Skill) int {
		if vt, ok := t.vocab.ForSkill(s.Name); ok {
			return pos[vt.Name] // 0: the job does not name it
		}
		return 0
	}
	// Studying skills enter only when the job names them, the first
	// maxStudying in job order, at the end of their category's group.
	var learning []profile.Skill
	for _, s := range p.Skills {
		if s.Evidence == profile.EvidenceStudying && jobPos(s) > 0 {
			learning = append(learning, s)
		}
	}
	sort.SliceStable(learning, func(a, b int) bool { return jobPos(learning[a]) < jobPos(learning[b]) })
	if len(learning) > maxStudying {
		learning = learning[:maxStudying]
	}
	groupOf := func(s profile.Skill) *group {
		label := categoryLabel(s.Category, doc.Lang)
		g, ok := byLabel[label]
		if !ok {
			g = &group{label: label, core: coreCategoryRank(s.Category)}
			byLabel[label] = g
			groups = append(groups, g)
		}
		return g
	}
	for _, s := range p.Skills {
		if s.Evidence == profile.EvidenceStudying {
			continue
		}
		g := groupOf(s)
		g.skills = append(g.skills, s)
		if vt, ok := t.vocab.ForSkill(s.Name); ok {
			g.weight += t.weights[vt.Name]
		}
	}
	for _, s := range learning {
		g := groupOf(s)
		g.learning = append(g.learning, s)
	}
	// The core categories (languages, then APIs) lead whatever the job
	// stresses: a back-end resume that opens with "Quality" reads wrong.
	sort.SliceStable(groups, func(a, b int) bool {
		ca, cb := groups[a].core, groups[b].core
		if (ca > 0) != (cb > 0) {
			return ca > 0
		}
		if ca > 0 {
			return ca < cb
		}
		return groups[a].weight > groups[b].weight
	})
	evRank := map[profile.Evidence]int{profile.EvidenceWork: 0, profile.EvidenceProject: 1}
	for _, g := range groups {
		count := map[string]int{}
		for _, s := range g.skills {
			count[s.Name] = t.factCount(s)
		}
		sort.SliceStable(g.skills, func(a, b int) bool {
			sa, sb := g.skills[a], g.skills[b]
			pa, pb := jobPos(sa), jobPos(sb)
			if (pa > 0) != (pb > 0) {
				return pa > 0
			}
			if pa > 0 {
				return pa < pb
			}
			if evRank[sa.Evidence] != evRank[sb.Evidence] {
				return evRank[sa.Evidence] < evRank[sb.Evidence]
			}
			return count[sa.Name] > count[sb.Name]
		})
		sg := SkillGroup{Label: g.label, backing: [][]string{}, core: g.core > 0}
		for _, s := range g.skills {
			var ids []string
			if vt, ok := t.vocab.ForSkill(s.Name); ok {
				for _, f := range p.Facts() {
					if t.factTerms(f)[vt.Name] {
						ids = append(ids, f.ID)
					}
				}
			}
			sg.backing = append(sg.backing, ids)
			name := skillItem(s, t.jobForm(s), doc.Lang, g.label)
			if strings.EqualFold(name, g.label) {
				// "Observabilidade: Observabilidade" reads as a mistake.
				name = s.Name
			}
			name = spellBoth(s, name, jobText)
			sg.Skills = append(sg.Skills, name)
			if jobPos(s) > 0 {
				sg.Matched++
			}
		}
		for _, s := range g.learning {
			name := spellBoth(s, t.display(s), jobText)
			sg.Skills = append(sg.Skills, name)
			sg.backing = append(sg.backing, nil)
			sg.Learning++
			doc.Studying = append(doc.Studying, name)
		}
		doc.Skills = append(doc.Skills, sg)
	}

	// Experience: every role, in profile order, with its best facts.
	for i, e := range p.Experience {
		max := maxBulletsPast
		if i == 0 {
			max = maxBulletsCurrent
		}
		title := e.Title
		if doc.Lang == EN && strings.TrimSpace(e.TitleEN) != "" {
			title = e.TitleEN
		}
		doc.Experience = append(doc.Experience, Entry{
			ID: e.ID, Title: title, Org: e.Company, Start: e.Start, End: e.End, Line: e.SummaryLine,
			Bullets: originals(t.pick(e.Facts, max)),
		})
	}

	// Projects: the ones that match the job, best first, at least one.
	type proj struct {
		pr    profile.Project
		leads int
		score float64
	}
	var projs []proj
	for _, pr := range p.Projects {
		x := proj{pr: pr}
		x.leads, x.score = t.projectRelevance(pr)
		projs = append(projs, x)
	}
	sort.SliceStable(projs, func(a, b int) bool {
		if projs[a].leads != projs[b].leads {
			return projs[a].leads > projs[b].leads
		}
		return projs[a].score > projs[b].score
	})
	for i, x := range projs {
		if i >= maxProjects || (i > 0 && x.score == 0) {
			break
		}
		doc.Projects = append(doc.Projects, t.projectEntry(x.pr))
	}
	t.addBackingFacts(doc)

	// Summary: one sentence naming the main required terms, the pinned
	// achievement, then the most relevant summary facts (never another
	// pinned fact with a number).
	ids := p.Summary
	if len(ids) == 0 {
		for _, f := range p.Facts() {
			ids = append(ids, f.ID)
		}
	}
	var sum []profile.Fact
	for _, id := range ids {
		if f, ok := byID[id]; ok && f.ID != t.ach.ID && !(f.Pin && strings.ContainsAny(f.Text, "0123456789")) {
			sum = append(sum, f)
		}
	}
	sort.SliceStable(sum, func(a, b int) bool { return t.rank[sum[a].ID] < t.rank[sum[b].ID] })
	if len(sum) > maxSummaryFacts {
		sum = sum[:maxSummaryFacts]
	}
	if b, ok := t.skillsSentence(doc); ok {
		doc.Summary = append(doc.Summary, b)
	}
	if t.ach.ID != "" {
		if text, ok := withoutI(t.ach.Text); ok {
			doc.Summary = append(doc.Summary, Bullet{Text: text, FactIDs: []string{t.ach.ID}, Original: true, achievement: true})
		}
	}
	for _, f := range sum {
		if text, ok := withoutI(f.Text); ok && thirdPerson(text) == "" {
			doc.Summary = append(doc.Summary, Bullet{Text: text, FactIDs: []string{f.ID}, Original: true})
		}
	}

	pick := func(base, en string) string {
		if doc.Lang == EN && strings.TrimSpace(en) != "" {
			return en
		}
		return base
	}
	for _, ed := range p.Education {
		status := statusLabel(ed.Status, doc.Lang)
		if doc.Lang == EN && strings.TrimSpace(ed.StatusEN) != "" {
			status = ed.StatusEN
		}
		doc.Education = append(doc.Education, EducationLine{
			Course: pick(ed.Course, ed.CourseEN), Institution: ed.Institution, Start: ed.Start, End: ed.End, Status: status,
		})
	}
	for _, l := range p.Languages {
		s := pick(l.Name, l.NameEN)
		if lv := pick(l.Level, l.LevelEN); lv != "" {
			s += " (" + lv + ")"
		}
		doc.Languages = append(doc.Languages, s)
	}
}

func (t *tailor) projectEntry(pr profile.Project) Entry {
	title := pr.Name
	if t.lang == EN && strings.TrimSpace(pr.NameEN) != "" {
		title = pr.NameEN
	}
	return Entry{
		ID: pr.ID, Title: title, Org: strings.Join(pr.Stack, ", "), URL: pr.URL,
		Start: pr.Start, End: pr.End, Bullets: originals(t.pick(pr.Facts, maxBulletsProject)),
	}
}

// addBackingFacts makes sure every required term a fact backs has one of
// those facts on the resume, so the experience section can name it.
func (t *tailor) addBackingFacts(doc *Doc) {
	shown := func() map[string]bool {
		m := map[string]bool{}
		for _, e := range append(append([]Entry(nil), doc.Experience...), doc.Projects...) {
			for _, b := range e.Bullets {
				for _, id := range b.FactIDs {
					for n := range t.factTerms(t.fact(id)) {
						m[n] = true
					}
				}
			}
		}
		return m
	}
	for _, jt := range doc.Terms {
		if !jt.Required || !jt.Coverable() || !jt.Backed || shown()[jt.Name] {
			continue
		}
		best, entry, isProject := "", "", false
		for _, e := range t.p.Experience {
			for _, f := range e.Facts {
				if t.factTerms(f)[jt.Name] && (best == "" || t.rank[f.ID] < t.rank[best]) {
					best, entry, isProject = f.ID, e.ID, false
				}
			}
		}
		for _, pr := range t.p.Projects {
			for _, f := range pr.Facts {
				if t.factTerms(f)[jt.Name] && (best == "" || t.rank[f.ID] < t.rank[best]) {
					best, entry, isProject = f.ID, pr.ID, true
				}
			}
		}
		if best == "" {
			continue
		}
		b := Bullet{Text: t.fact(best).Text, FactIDs: []string{best}, Original: true}
		list := &doc.Experience
		if isProject {
			list = &doc.Projects
		}
		found := false
		for i := range *list {
			if (*list)[i].ID == entry {
				e := &(*list)[i]
				e.Bullets = append(e.Bullets, b)
				sort.SliceStable(e.Bullets, func(x, y int) bool { return t.rank[e.Bullets[x].FactIDs[0]] < t.rank[e.Bullets[y].FactIDs[0]] })
				found = true
			}
		}
		if !found && isProject {
			for _, pr := range t.p.Projects {
				if pr.ID == entry {
					e := t.projectEntry(pr)
					if !containsFact(e.Bullets, best) {
						e.Bullets = append(e.Bullets, b)
					}
					doc.Projects = append(doc.Projects, e)
				}
			}
		}
	}
}

func containsFact(bs []Bullet, id string) bool {
	for _, b := range bs {
		for _, x := range b.FactIDs {
			if x == id {
				return true
			}
		}
	}
	return false
}

func (t *tailor) fact(id string) profile.Fact {
	for _, f := range t.p.Facts() {
		if f.ID == id {
			return f
		}
	}
	return profile.Fact{}
}

// summaryTermList picks the terms the summary names: the job's required
// terms the profile covers, in job order, topped up with other covered terms
// to reach three.
func (t *tailor) summaryTermList(doc *Doc) []JobTerm {
	var req, other []JobTerm
	for _, jt := range doc.Terms {
		if !jt.Coverable() {
			continue
		}
		if jt.Required {
			req = append(req, jt)
		} else {
			other = append(other, jt)
		}
	}
	out := req
	for _, o := range other {
		if len(out) >= 3 {
			break
		}
		out = append(out, o)
	}
	if len(out) > summaryTerms {
		out = out[:summaryTerms]
	}
	return out
}

// skillsSentence opens the summary with a noun phrase of the candidate's
// function (headlineFunction), the lead languages used at work and the main
// covered terms, split by where they were used, so it never presents a
// project skill as work experience: "Desenvolvedor back-end em Golang, com
// experiência profissional em logs e métricas; em projetos próprios,
// Kubernetes." It has no conjugated verb.
func (t *tailor) skillsSentence(doc *Doc) (Bullet, bool) {
	terms := t.summaryTermList(doc)
	if len(terms) == 0 {
		return Bullet{}, false
	}
	lead := map[string]bool{}
	for _, s := range t.leads {
		if s.Evidence == profile.EvidenceWork {
			lead[s.Name] = true
		}
	}
	var leads, work, proj []string
	var ids []string
	seen := map[string]bool{}
	for _, jt := range terms {
		name := jt.Name
		isLead := false
		if vt, ok := t.vocab.Term(jt.Name); ok && vt.Skill != nil {
			name = t.display(*vt.Skill)
			isLead = lead[vt.Skill.Name]
			form := t.jobForm(*vt.Skill)
			if vt.Skill.LabelPT != "" || vt.Skill.LabelEN != "" || (form != "" && form == strings.ToLower(form) && strings.EqualFold(name, form)) {
				// A concept, not a product: lower case inside the
				// sentence ("com processamento assíncrono", "e
				// criptografia").
				name = lowerItem(name)
			}
		}
		switch {
		case isLead && jt.Evidence == profile.EvidenceWork:
			leads = append(leads, name)
		case jt.Evidence == profile.EvidenceWork:
			work = append(work, name)
		default:
			proj = append(proj, name)
		}
		id := "skill:" + jt.Name
		best := ""
		for _, f := range t.p.Facts() {
			if t.factTerms(f)[jt.Name] && (best == "" || t.rank[f.ID] < t.rank[best]) {
				best = f.ID
			}
		}
		if best != "" {
			id = best
		}
		if !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	fn := t.headlineFunction(doc)
	var s string
	if doc.Lang == PT {
		if fn == "" {
			fn = "Desenvolvedor back-end"
			if strings.HasPrefix(t.p.Headline, "Desenvolvedora") {
				fn = "Desenvolvedora back-end"
			}
		}
		s = fn
		if len(leads) > 0 {
			s += " em " + andList(leads, "e")
		}
		if len(work) > 0 {
			s += ", com experiência profissional em " + andList(work, "e")
		}
		if len(proj) > 0 {
			s += "; em projetos próprios, " + andList(proj, "e")
		}
	} else {
		if fn == "" {
			fn = "Back-end developer"
		}
		s = fn
		if len(leads) > 0 {
			s += " in " + andList(leads, "and")
		}
		if len(work) > 0 {
			s += ", with professional experience in " + andList(work, "and")
		}
		if len(proj) > 0 {
			s += "; in personal projects, " + andList(proj, "and")
		}
	}
	return Bullet{Text: s + ".", FactIDs: ids, Original: true, skillsLine: true}, true
}

var parenRe = regexp.MustCompile(`\s*\([^)]*\)`)

// headlineFunction is the function the headline names, as a noun phrase for
// the summary: its first part (before "|"), without parentheses, cut before
// the first technology, with title-case words after the first in lower case
// ("Desenvolvedor Back-end | Go" -> "Desenvolvedor back-end", "Backend
// Engineer (Go)" -> "Backend engineer"). "" when the headline opens with a
// technology or is empty.
func (t *tailor) headlineFunction(doc *Doc) string {
	h := strings.TrimSpace(strings.SplitN(doc.Headline, "|", 2)[0])
	h = strings.TrimSpace(parenRe.ReplaceAllString(h, ""))
	var out []string
	for i, w := range strings.Fields(h) {
		if len(t.vocab.FindProse(w)) > 0 || levelRe.MatchString(w) {
			break
		}
		if i > 0 {
			r, n := utf8.DecodeRuneInString(w)
			if unicode.IsUpper(r) && strings.ToLower(w[n:]) == w[n:] {
				w = string(unicode.ToLower(r)) + w[n:]
			}
		}
		out = append(out, w)
	}
	return strings.Join(out, " ")
}

func andList(xs []string, and string) string {
	switch len(xs) {
	case 0:
		return ""
	case 1:
		return xs[0]
	}
	return strings.Join(xs[:len(xs)-1], ", ") + " " + and + " " + xs[len(xs)-1]
}

// dupShare is the share of a summary sentence's words that, found in one
// bullet, makes the sentence a repeat of that bullet.
const dupShare = 0.6

// words returns the words of four or more letters of a text, lower case and
// without accents.
func words(s string) map[string]bool {
	out := map[string]bool{}
	for _, w := range strings.Fields(foldASCII(strings.ToLower(s))) {
		if len(w) >= 4 {
			out[w] = true
		}
	}
	return out
}

// repeats reports whether most words of a sentence are in another text.
func repeats(sentence, other string) bool {
	a, b := words(sentence), words(other)
	if len(a) == 0 {
		return false
	}
	n := 0
	for w := range a {
		if b[w] {
			n++
		}
	}
	return float64(n) >= dupShare*float64(len(a))
}

// dedupeSummary drops the summary sentences that repeat a bullet of the
// resume: the reader sees the same line twice and the summary says nothing
// new. The skills sentence stays, and so does the pinned achievement: its
// bullet stays too, the one repeat on purpose, since recruiters and ATS
// rankers read the summary first and the achievement is the impact.
func (t *tailor) dedupeSummary(doc *Doc) {
	var bullets []string
	for _, e := range append(append([]Entry(nil), doc.Experience...), doc.Projects...) {
		for _, b := range e.Bullets {
			bullets = append(bullets, b.Text)
		}
	}
	var out []Bullet
	for _, s := range doc.Summary {
		dup := false
		for _, b := range bullets {
			if repeats(s.Text, b) {
				dup = true
				break
			}
		}
		if dup && !s.skillsLine && !t.isAchievement(s) {
			doc.Notes = append(doc.Notes, "summary sentence dropped, it repeats a bullet: "+s.Text)
			continue
		}
		out = append(out, s)
	}
	doc.Summary = out
}

// ensureSummaryTerms adds the skills sentence when the model's summary names
// fewer than three of the main terms (or all of them, when fewer).
func (t *tailor) ensureSummaryTerms(doc *Doc) {
	terms := t.summaryTermList(doc)
	var text strings.Builder
	for _, b := range doc.Summary {
		text.WriteString(b.Text + "\n")
	}
	named := 0
	for _, jt := range terms {
		if vt, ok := t.vocab.Term(jt.Name); ok && vt.InProse(text.String()) {
			named++
		}
	}
	if named >= min(3, len(terms)) {
		return
	}
	if b, ok := t.skillsSentence(doc); ok {
		doc.Summary = append([]Bullet{b}, doc.Summary...)
	}
}

// ensureOpening makes the summary open with the function: when its first
// sentence opens with a verb, the skills sentence (a noun phrase) goes
// first, moved there when the summary already has it.
func (t *tailor) ensureOpening(doc *Doc) {
	if len(doc.Summary) > 0 && (doc.Summary[0].skillsLine || !opensWithVerb(doc.Summary[0].Text)) {
		return
	}
	for i, b := range doc.Summary {
		if b.skillsLine {
			doc.Summary = slices.Insert(append(doc.Summary[:i:i], doc.Summary[i+1:]...), 0, b)
			return
		}
	}
	if b, ok := t.skillsSentence(doc); ok {
		doc.Summary = append([]Bullet{b}, doc.Summary...)
		doc.Notes = append(doc.Notes, "summary opened with a verb; the function sentence goes first")
	}
}

var levelRe = regexp.MustCompile(`(?i)\b(pleno|mid[- ]level|j[úu]nior)\b`)

// headline is the profile's headline (headline_en on an English resume)
// plus, at most, one technology the job asks for that the candidate used at
// work and a fact lists, when the headline does not name it yet (see
// headlineExtra). A project or studying skill never reaches the headline,
// nor does a concept (a skill with a label, "Logs e métricas"): the title is
// the candidate's, not a list of the job's keywords. Without a headline in
// the resume's language it falls back to builtHeadline.
func (t *tailor) headline(doc *Doc) string {
	base := strings.TrimSpace(t.p.Headline)
	if doc.Lang == EN && strings.TrimSpace(t.p.HeadlineEN) != "" {
		base = strings.TrimSpace(t.p.HeadlineEN)
	} else if base == "" || doc.Lang != t.profileLang() {
		base = t.builtHeadline(doc)
	}
	if extra := t.headlineExtra(doc, base); extra != "" {
		base += " | " + extra
	}
	return base
}

// headlineExtra is the one technology the headline may add: the first
// required job term, in job order, that the candidate used at work, that a
// fact lists, that is a technology and not a concept, and that the headline
// does not name yet. "" when there is none.
func (t *tailor) headlineExtra(doc *Doc, headline string) string {
	for _, jt := range doc.Terms {
		if !jt.Required || jt.Evidence != profile.EvidenceWork {
			continue
		}
		vt, ok := t.vocab.Term(jt.Name)
		if !ok || vt.Skill == nil || vt.Skill.Evidence != profile.EvidenceWork || t.factCount(*vt.Skill) == 0 {
			continue
		}
		if vt.Skill.LabelPT != "" || vt.Skill.LabelEN != "" {
			continue
		}
		named := vt.InProse(headline)
		for _, n := range vt.Skill.Terms() {
			named = named || containsFold(headline, n)
		}
		if named {
			continue
		}
		return t.headlineName(*vt.Skill)
	}
	return ""
}

// builtHeadline names the role for a resume in a language the profile's
// headline is not in: back-end, the languages the job asks for (Go, Node.js
// or both, spelled the job's way; see leadLanguages) and the current level
// when the current title states one, never a level above it. Without Go or
// Node.js in the profile it keeps the profile headline.
func (t *tailor) builtHeadline(doc *Doc) string {
	lang := doc.Lang
	if len(t.leads) == 0 {
		return t.p.Headline
	}
	and := "and"
	if lang == PT {
		and = "e"
	}
	var names []string
	for _, s := range t.leads {
		names = append(names, t.display(s))
	}
	leadName := andList(names, and)
	level := ""
	if len(t.p.Experience) > 0 {
		level = strings.ToLower(levelRe.FindString(t.p.Experience[0].Title))
	}
	var h string
	if lang == PT {
		noun := "Desenvolvedor"
		if strings.HasPrefix(t.p.Headline, "Desenvolvedora") {
			noun = "Desenvolvedora"
		}
		h = noun + " Back-end " + leadName
		switch level {
		case "pleno":
			h += " Pleno"
		case "júnior", "junior":
			h += " Júnior"
		}
	} else {
		h = "Back-end Developer (" + leadName + ")"
		switch level {
		case "pleno", "mid-level", "mid level":
			h = "Mid-level " + h
		case "júnior", "junior":
			h = "Junior " + h
		}
	}
	return h
}

// headlineName is how the headline writes a skill: its display name, but an
// acronym alone ("AWS", not "Amazon Web Services (AWS)").
func (t *tailor) headlineName(s profile.Skill) string {
	if s.Label(string(t.lang)) == s.Name {
		if _, acr := acronymPair(s); acr != "" {
			return acr
		}
	}
	return t.display(s)
}

// projectRelevance ranks a project for this job: how many of the job's lead
// languages it used (leadLanguages), then the summed weight of the distinct
// job terms its facts and stack name. Each term counts once, so a project
// with many facts on one skill does not outrank one that uses the language
// the job asks for; the profile order only breaks ties.
func (t *tailor) projectRelevance(pr profile.Project) (leads int, score float64) {
	terms := map[string]bool{}
	for _, f := range pr.Facts {
		for n := range t.factTerms(f) {
			terms[n] = true
		}
	}
	for _, vt := range t.vocab.FindProse(strings.Join(pr.Stack, ", ")) {
		terms[vt.Name] = true
	}
	for n := range terms {
		score += t.weights[n]
	}
	for _, l := range t.leads {
		if vt, ok := t.vocab.ForSkill(l.Name); ok && terms[vt.Name] {
			leads++
		}
	}
	return leads, score
}

// capSummary keeps the summary within maxSummaryWords: it drops sentences
// from the end, never the opening one nor the achievement.
func (t *tailor) capSummary(doc *Doc) {
	count := func() int {
		n := 0
		for _, b := range doc.Summary {
			n += len(strings.Fields(b.Text))
		}
		return n
	}
	for count() > maxSummaryWords {
		i := len(doc.Summary) - 1
		for i > 0 && t.isAchievement(doc.Summary[i]) {
			i--
		}
		if i <= 0 {
			doc.Notes = append(doc.Notes, "summary has "+strconv.Itoa(count())+" words, above "+strconv.Itoa(maxSummaryWords)+", with nothing left to drop")
			return
		}
		doc.Notes = append(doc.Notes, "summary sentence dropped to stay within "+strconv.Itoa(maxSummaryWords)+" words: "+doc.Summary[i].Text)
		doc.Summary = append(doc.Summary[:i:i], doc.Summary[i+1:]...)
	}
}
