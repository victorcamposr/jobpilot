package resume

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/victorcamposr/jobpilot/internal/llm"
	"github.com/victorcamposr/jobpilot/internal/profile"
)

// systemPrompt holds the rules the model gets. The validator enforces the
// ones that matter whatever the model does.
const systemPrompt = `You tailor a resume to a job posting. You get, as JSON, the job text and the candidate's facts (each with an id), grouped by role or project, plus the candidate's skills. Rules:
1. Say only what the cited facts say. Never add a technology, tool, number, metric, team size, duration, seniority word (senior, lead, specialist, expert, staff) or credential (certified, certification) that the cited facts do not state.
2. Every bullet and every summary sentence lists in "fact_ids" the ids of the facts it restates. A bullet cites only facts of its own entry.
3. Rephrase each fact to echo the job's wording where the fact supports it. Keep every number exactly as in the fact. Keep technology names as written; you may use another name only if it is an alias listed in the skills.
4. Write in LANGUAGE. Translate faithfully; never translate technology names. A skill with a "label" is a concept: write it with that label, in LANGUAGE.
5. Skills with evidence "studying" are still being learned: never present them as experience and never mention them in the headline, summary or bullets (the skills section lists them on its own).
6. One bullet per fact, in the order given (a fact marked "pinned" always keeps a bullet of its own); two facts of the same entry may be merged into one bullet citing both. At most 35 words per bullet, no pronouns. Every bullet opens with an action verb, never with the noun made from it: in Portuguese the first person singular, as the facts are written ("Consolidei", "Desenvolvo", "Automatizei", never "Consolidação de", "Desenvolvimento de"); in English the verb alone ("Merged", "Build", never "Migration of", "Development of").
7. "summary" has 2 or 3 sentences, at most 70 words in all, that present the candidate at a higher level than the bullets: first the candidate's function as the headline words it ("Desenvolvedor back-end", "Back-end developer"), never the employer's internal job title, then what they build with which summary_terms; then the strengths several facts show; then, if relevant, the personal projects. Never copy or closely paraphrase a bullet: each sentence combines at least two facts into a broader statement and cites them all. It names the summary_terms the facts back, never one they do not. A sentence that draws on a project fact says it was in a personal or open source project; never let a project fact read as work at a company. When summary_achievement is given, the second sentence restates that one fact as an achievement, with its numbers exactly as in the fact, and cites its id: it is the one sentence that may stand on a single fact and echo its bullet. No other summary sentence repeats a number of a fact marked "pinned". All summary sentences share one voice and none is in the first person, even when the fact is: in Portuguese the third person or impersonal ("Consolidou", "Desenvolve", never "Consolidei", "Desenvolvo"), in English the resume style without "I" or "my" ("Merged", never "I merged").
8. "headline" is one line phrased like the job title: back-end, every language in lead_languages (as the job spells it), the level of current_title and nothing above it (never senior, lead, specialist, staff), then up to three other technologies that a fact lists in its "skills", each by its short name (the acronym alone: "AWS", never "Amazon Web Services (AWS)"). suggested_headline is a safe answer.
9. "line" restates the entry's one-line description, translated if needed; leave it empty when the entry has none.
10. Applicant tracking systems match words. Where a fact backs a job term, write it the way the job does (job_terms.job_spelling) if that spelling is the skill's name or one of its aliases; otherwise keep the profile's name. Spell an acronym out once with the acronym in parentheses only when the skills list that long form as its name or alias: "Amazon Web Services (AWS)", "Dead Letter Queue (DLQ)"; otherwise keep the acronym alone.
11. Plain characters only: no em dashes, curly quotes, emoji, arrows or symbols.
Answer with JSON only, no prose, in this shape:
{"headline": "...", "summary": [{"text": "...", "fact_ids": ["..."]}], "entries": [{"id": "...", "line": "...", "bullets": [{"text": "...", "fact_ids": ["..."]}]}]}`

type llmFact struct {
	ID     string   `json:"id"`
	Text   string   `json:"text"`
	Skills []string `json:"skills,omitempty"`
	// Pinned marks a key achievement the candidate wants on every resume.
	Pinned bool `json:"pinned,omitempty"`
}

type llmEntry struct {
	ID    string    `json:"id"`
	Kind  string    `json:"kind"`
	Title string    `json:"title"`
	Org   string    `json:"organization,omitempty"`
	Line  string    `json:"line,omitempty"`
	Facts []llmFact `json:"facts"`
}

type llmSkill struct {
	Name    string   `json:"name"`
	Aliases []string `json:"aliases,omitempty"`
	// Label is how the resume's language writes the skill, when the
	// profile gives one.
	Label    string `json:"label,omitempty"`
	Evidence string `json:"evidence"`
}

type llmRequest struct {
	Language          string       `json:"language"`
	Job               llmJob       `json:"job"`
	JobTerms          []llmJobTerm `json:"job_terms"`
	SummaryTerms      []string     `json:"summary_terms"`
	Headline          string       `json:"current_headline"`
	SuggestedHeadline string       `json:"suggested_headline"`
	// LeadLanguages are the languages the job asks for that the
	// candidate has used (Go, Node.js or both), as the job spells them.
	LeadLanguages []string `json:"lead_languages,omitempty"`
	CurrentTitle  string   `json:"current_title"`
	SummaryFacts  []string `json:"summary_fact_ids"`
	// SummaryAchievement is the pinned fact the summary's second sentence
	// restates (achievementFact).
	SummaryAchievement *llmFact   `json:"summary_achievement,omitempty"`
	Skills             []llmSkill `json:"skills"`
	Entries            []llmEntry `json:"entries"`
}

type llmJobTerm struct {
	Term        string `json:"term"`
	JobSpelling string `json:"job_spelling"`
	Required    bool   `json:"required"`
	// Candidate is the evidence of the profile skill, or "no".
	Candidate string `json:"candidate_has"`
}

type llmJob struct {
	Title   string `json:"title"`
	Company string `json:"company"`
	Text    string `json:"text"`
}

type llmReply struct {
	Headline string   `json:"headline"`
	Summary  []Bullet `json:"summary"`
	Entries  []struct {
		ID      string   `json:"id"`
		Line    string   `json:"line"`
		Bullets []Bullet `json:"bullets"`
	} `json:"entries"`
}

const maxJobText = 8000

// request builds what the model sees: the job, the skills and the facts the
// deterministic pass selected. Nothing else of the profile goes out.
func (t *tailor) request(doc *Doc) llmRequest {
	lang := "Portuguese (Brazil)"
	if doc.Lang == EN {
		lang = "English"
	}
	text := t.job.Description
	if r := []rune(text); len(r) > maxJobText {
		text = string(r[:maxJobText])
	}
	req := llmRequest{
		Language:          lang,
		Job:               llmJob{Title: t.job.Title, Company: t.job.Company, Text: text},
		Headline:          t.p.Headline,
		SuggestedHeadline: doc.Headline,
	}
	for _, s := range t.leads {
		req.LeadLanguages = append(req.LeadLanguages, t.display(s))
	}
	for _, jt := range doc.Terms {
		has := string(jt.Evidence)
		if has == "" {
			has = "no"
		}
		req.JobTerms = append(req.JobTerms, llmJobTerm{Term: jt.Name, JobSpelling: jt.Form, Required: jt.Required, Candidate: has})
	}
	for _, jt := range t.summaryTermList(doc) {
		req.SummaryTerms = append(req.SummaryTerms, jt.Form)
	}
	if len(doc.Experience) > 0 {
		req.CurrentTitle = doc.Experience[0].Title
	}
	for _, b := range doc.Summary {
		for _, id := range b.FactIDs {
			if !strings.HasPrefix(id, "skill:") {
				req.SummaryFacts = append(req.SummaryFacts, id)
			}
		}
	}
	if t.ach.ID != "" {
		req.SummaryAchievement = &llmFact{ID: t.ach.ID, Text: t.ach.Text, Pinned: true}
	}
	for _, s := range t.p.Skills {
		ls := llmSkill{Name: s.Name, Aliases: s.Terms()[1:], Evidence: string(s.Evidence)}
		if l := s.Label(string(doc.Lang)); l != s.Name {
			ls.Label = l
		}
		req.Skills = append(req.Skills, ls)
	}
	facts := map[string]profile.Fact{}
	for _, f := range t.p.Facts() {
		facts[f.ID] = f
	}
	add := func(kind string, e Entry) {
		le := llmEntry{ID: e.ID, Kind: kind, Title: e.Title, Org: e.Org, Line: e.Line}
		for _, b := range e.Bullets {
			for _, id := range b.FactIDs {
				f := facts[id]
				le.Facts = append(le.Facts, llmFact{ID: f.ID, Text: f.Text, Skills: f.Skills, Pinned: f.Pin})
			}
		}
		req.Entries = append(req.Entries, le)
	}
	for _, e := range doc.Experience {
		add("experience", e)
	}
	for _, e := range doc.Projects {
		add("project", e)
	}
	return req
}

// rewrite asks the model to rephrase the selected facts and keeps only what
// the validator accepts. A refused bullet falls back to its fact's text.
// focus lists job terms the bullets should name (second pass).
func (t *tailor) rewrite(ctx context.Context, doc *Doc, p llm.Provider, focus []string) error {
	req := t.request(doc)
	payload, err := json.MarshalIndent(req, "", " ")
	if err != nil {
		return err
	}
	system := strings.Replace(systemPrompt, "LANGUAGE", req.Language, 1)
	prompt := "Tailor this resume. Input:\n" + string(payload)
	if len(focus) > 0 {
		var lines []string
		for _, name := range focus {
			var ids []string
			for _, e := range req.Entries {
				for _, f := range e.Facts {
					if t.factTerms(t.fact(f.ID))[name] {
						ids = append(ids, f.ID)
					}
				}
			}
			form := name
			for _, jt := range doc.Terms {
				if jt.Name == name {
					form = jt.Form
				}
			}
			lines = append(lines, "- "+form+" (stated by facts "+strings.Join(ids, ", ")+")")
		}
		prompt += "\n\nA previous answer left these required job terms out of the bullets although the facts state them. " +
			"Name each one in the bullet of a fact that states it, still following every rule:\n" + strings.Join(lines, "\n")
	}

	if t.ach.ID != "" {
		prompt += "\n\nThe summary must have a sentence that cites fact " + strconv.Quote(t.ach.ID) +
			" and restates it as an achievement with its numbers (" + strings.Join(numberList(t.ach.Text), ", ") +
			"), in the same voice as the other summary sentences."
	}

	var reply llmReply
	var lastErr error
	for attempt := 0; attempt < 2; attempt++ {
		out, err := p.Complete(ctx, system, prompt)
		if err != nil {
			return err // the CLI failed or timed out: a retry would too
		}
		raw, err := llm.ExtractJSON(out)
		if err == nil {
			err = json.Unmarshal([]byte(raw), &reply)
		}
		if err == nil {
			lastErr = nil
			break
		}
		lastErr = err
		prompt += "\n\nYour previous answer was not valid JSON (" + err.Error() + "). Answer with the JSON object only."
	}
	if lastErr != nil {
		return fmt.Errorf("unusable answer: %w", lastErr)
	}
	t.apply(doc, reply)
	return nil
}

// apply merges a model reply into the deterministic doc, validating every
// sentence.
func (t *tailor) apply(doc *Doc, reply llmReply) {
	reject := func(where, text string, ids []string, reason string) {
		doc.Rejections = append(doc.Rejections, Rejection{Where: where, Text: text, FactIDs: ids, Reason: reason})
	}

	if h := strings.TrimSpace(reply.Headline); h != "" {
		if reason := t.val.CheckHeadline(h); reason != "" {
			reject("headline", h, nil, reason)
		} else {
			doc.Headline = t.shortHeadline(h)
		}
	}

	var summary []Bullet
	for _, b := range reply.Summary {
		b.Text = t.midCase(strings.TrimSpace(b.Text))
		if reason := t.val.Check(b.Text, b.FactIDs, Scope{Summary: true}); reason != "" {
			reject("summary", b.Text, b.FactIDs, reason)
			continue
		}
		if t.cutShort(b.Text, nil) {
			reject("summary", b.Text, b.FactIDs, cutShortReason)
			continue
		}
		if firstPerson(b.Text) {
			reject("summary", b.Text, b.FactIDs, "written in the first person; the summary is impersonal")
			continue
		}
		if id := t.secondAchievement(b); id != "" {
			reject("summary", b.Text, b.FactIDs, fmt.Sprintf("repeats a number of pinned fact %q; the summary names one pinned achievement", id))
			continue
		}
		summary = append(summary, Bullet{Text: b.Text, FactIDs: b.FactIDs})
	}
	// The achievement sentence goes second and survives the cap.
	for i, b := range summary {
		if t.isAchievement(b) {
			b.achievement = true
			summary = slices.Insert(append(summary[:i:i], summary[i+1:]...), min(1, len(summary)-1), b)
			break
		}
	}
	if len(summary) > maxSummary {
		summary = summary[:maxSummary]
	}
	if len(summary) > 0 {
		doc.Summary = summary
	} else if len(reply.Summary) > 0 {
		doc.Notes = append(doc.Notes, "every summary sentence was refused; the summary keeps the original fact texts")
	}

	entries := map[string]*Entry{}
	kinds := map[string]string{}
	for i := range doc.Experience {
		entries[doc.Experience[i].ID] = &doc.Experience[i]
		kinds[doc.Experience[i].ID] = "experience"
	}
	for i := range doc.Projects {
		entries[doc.Projects[i].ID] = &doc.Projects[i]
		kinds[doc.Projects[i].ID] = "project"
	}
	for _, re := range reply.Entries {
		e, ok := entries[re.ID]
		if !ok {
			reject("entry "+re.ID, "", nil, "unknown entry id")
			continue
		}
		where := kinds[re.ID] + " " + re.ID

		if line := strings.TrimSpace(re.Line); line != "" && e.Line != "" && line != e.Line {
			if reason := t.val.Check(line, []string{lineID(e.ID)}, Scope{Entry: e.ID}); reason != "" {
				reject(where+" line", line, []string{lineID(e.ID)}, reason)
			} else {
				e.Line = t.midCase(line)
			}
		}

		selected := map[string]Bullet{}
		for _, b := range e.Bullets {
			selected[b.FactIDs[0]] = b
		}
		used := map[string]bool{}
		var out []Bullet
		for _, b := range re.Bullets {
			b.Text = t.midCase(strings.TrimSpace(b.Text))
			reason := t.val.Check(b.Text, b.FactIDs, Scope{Entry: e.ID})
			if reason == "" && t.cutShort(b.Text, b.FactIDs) {
				reason = cutShortReason
			}
			if reason == "" && t.nominalized(b.Text, b.FactIDs) {
				reason = "opens with a noun instead of an action verb; the fact text stays"
			}
			if reason == "" {
				fresh := false
				for _, id := range b.FactIDs {
					if _, ok := selected[id]; !ok {
						reason = fmt.Sprintf("fact %q was not selected for this job", id)
						break
					}
					if !used[id] {
						fresh = true
					}
				}
				if reason == "" && !fresh {
					reason = "repeats facts already used"
				}
			}
			if reason != "" {
				reject(where, b.Text, b.FactIDs, reason)
				continue
			}
			for _, id := range b.FactIDs {
				used[id] = true
			}
			out = append(out, Bullet{Text: b.Text, FactIDs: b.FactIDs})
		}
		// Facts no accepted bullet covers keep their original text.
		for _, b := range e.Bullets {
			if !used[b.FactIDs[0]] {
				out = append(out, b)
			}
		}
		first := func(b Bullet) int {
			best := len(t.rank)
			for _, id := range b.FactIDs {
				if r, ok := t.rank[id]; ok && r < best {
					best = r
				}
			}
			return best
		}
		sort.SliceStable(out, func(a, b int) bool { return first(out[a]) < first(out[b]) })
		e.Bullets = out
	}
}

// achievementPrompt asks for the one summary sentence that restates the
// pinned achievement, when the full rewrite left it out.
const achievementPrompt = `You write one sentence of a resume summary. You get, as JSON, the job, one fact of the candidate with its id, and the summary sentences already written. Rules:
1. Restate that fact as an achievement in one sentence of at most 35 words. Keep every number exactly as in the fact. Say only what the fact says: never add a technology, tool, number, metric, seniority word or credential.
2. Write in LANGUAGE, in the voice of the other summary sentences and never in the first person, even when the fact is: VOICE
3. Keep technology names as written. Plain characters only: no em dashes, curly quotes, emoji, arrows or symbols.
Answer with JSON only, no prose, in this shape:
{"text": "...", "fact_ids": ["FACT"]}`

type achievementRequest struct {
	Language string   `json:"language"`
	Job      llmJob   `json:"job"`
	Fact     llmFact  `json:"fact"`
	Numbers  []string `json:"numbers_to_keep"`
	Summary  []string `json:"summary_sentences"`
}

// hasAchievement reports whether a summary sentence restates the pinned
// achievement.
func (t *tailor) hasAchievement(doc *Doc) bool {
	for _, b := range doc.Summary {
		if t.isAchievement(b) {
			return true
		}
	}
	return false
}

// askAchievement makes one request for the achievement sentence alone and
// adds it to the summary when the validator accepts it. A refused answer is
// a rejection; placeAchievement then falls back to the fact text.
func (t *tailor) askAchievement(ctx context.Context, doc *Doc, p llm.Provider) error {
	lang, voice := "Portuguese (Brazil)", `third person or impersonal ("Consolidou", "Desenvolve", "Automatizou", never "Consolidei", "Desenvolvo", "Automatizei").`
	if doc.Lang == EN {
		lang, voice = "English", `resume style without "I" or "my", starting with the verb ("Merged", never "I merged").`
	}
	req := achievementRequest{
		Language: lang,
		Job:      llmJob{Title: t.job.Title, Company: t.job.Company},
		Fact:     llmFact{ID: t.ach.ID, Text: t.ach.Text, Skills: t.ach.Skills, Pinned: true},
		Numbers:  numberList(t.ach.Text),
	}
	for _, b := range doc.Summary {
		req.Summary = append(req.Summary, b.Text)
	}
	payload, err := json.MarshalIndent(req, "", " ")
	if err != nil {
		return err
	}
	system := strings.NewReplacer("LANGUAGE", lang, "VOICE", voice, "FACT", t.ach.ID).Replace(achievementPrompt)
	out, err := p.Complete(ctx, system, "Write the achievement sentence. Input:\n"+string(payload))
	if err != nil {
		return err
	}
	var b Bullet
	raw, err := llm.ExtractJSON(out)
	if err == nil {
		err = json.Unmarshal([]byte(raw), &b)
	}
	if err != nil {
		return fmt.Errorf("unusable answer: %w", err)
	}
	b.Text = t.midCase(strings.TrimSpace(b.Text))
	reason := t.val.Check(b.Text, b.FactIDs, Scope{Summary: true})
	switch {
	case reason != "":
	case t.cutShort(b.Text, nil):
		reason = cutShortReason
	case firstPerson(b.Text):
		reason = "written in the first person; the summary is impersonal"
	case t.secondAchievement(b) != "":
		reason = fmt.Sprintf("repeats a number of pinned fact %q; the summary names one pinned achievement", t.secondAchievement(b))
	case !t.isAchievement(b):
		reason = fmt.Sprintf("does not restate pinned fact %q with its number", t.ach.ID)
	}
	if reason != "" {
		doc.Rejections = append(doc.Rejections, Rejection{Where: "summary achievement", Text: b.Text, FactIDs: b.FactIDs, Reason: reason})
		return nil
	}
	doc.Summary = append(doc.Summary, Bullet{Text: b.Text, FactIDs: b.FactIDs, achievement: true})
	return nil
}

// shortHeadline writes every acronym skill of a headline by its acronym
// alone: "Amazon Web Services (AWS)" and "Amazon Web Services" become "AWS".
// The long form belongs to the skills section.
func (t *tailor) shortHeadline(h string) string {
	for _, s := range t.p.Skills {
		long, acr := acronymPair(s)
		if acr == "" {
			continue
		}
		l, a := regexp.QuoteMeta(long), regexp.QuoteMeta(acr)
		h = regexp.MustCompile(`(?i)\b`+l+`\s*\(\s*`+a+`\s*\)`).ReplaceAllString(h, acr)
		h = regexp.MustCompile(`(?i)\b`+l+`\b`).ReplaceAllString(h, acr)
	}
	return h
}

const cutShortReason = "looks cut short; the fact text stays"

// cutShort reports whether a sentence stops halfway (truncated). Bullets
// pass the facts they cite, to catch one that stops where its fact goes on;
// summary sentences pass none, since they condense on purpose.
func (t *tailor) cutShort(text string, ids []string) bool {
	var facts []string
	for _, id := range ids {
		facts = append(facts, t.fact(id).Text)
	}
	return truncated(text, facts)
}

// nominalized reports whether a bullet opens with a noun made from a verb
// ("Consolidação de", "Migration of") while its first cited fact opens
// with the verb: bullets keep the action verb.
func (t *tailor) nominalized(text string, ids []string) bool {
	if len(ids) == 0 || !nounOpening(text) {
		return false
	}
	return !nounOpening(t.fact(ids[0]).Text)
}

// nounOpening reports whether a text opens with a word ending like a noun
// made from a verb.
func nounOpening(s string) bool {
	w := plainWords(s)
	if len(w) == 0 {
		return false
	}
	for _, suf := range []string{"cao", "coes", "mento", "mentos", "tion", "tions"} {
		if len(w[0]) > len(suf)+2 && strings.HasSuffix(w[0], suf) {
			return true
		}
	}
	return false
}
