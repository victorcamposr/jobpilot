package resume

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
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
4. Write in LANGUAGE. Translate faithfully; never translate technology names.
5. Skills with evidence "studying" are still being learned: never present them as experience and never mention them.
6. One bullet per fact, in the order given; two facts of the same entry may be merged into one bullet citing both. At most 35 words per bullet, no pronouns.
7. "summary" has 2 or 3 sentences about the candidate's work, each citing the facts it restates; it may draw on facts of any entry. "headline" is one line with the candidate's role and the main technologies they used; no seniority word that the current title lacks.
8. "line" restates the entry's one-line description, translated if needed; leave it empty when the entry has none.
Answer with JSON only, no prose, in this shape:
{"headline": "...", "summary": [{"text": "...", "fact_ids": ["..."]}], "entries": [{"id": "...", "line": "...", "bullets": [{"text": "...", "fact_ids": ["..."]}]}]}`

type llmFact struct {
	ID     string   `json:"id"`
	Text   string   `json:"text"`
	Skills []string `json:"skills,omitempty"`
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
	Name     string   `json:"name"`
	Aliases  []string `json:"aliases,omitempty"`
	Evidence string   `json:"evidence"`
}

type llmRequest struct {
	Language     string     `json:"language"`
	Job          llmJob     `json:"job"`
	Headline     string     `json:"current_headline"`
	CurrentTitle string     `json:"current_title"`
	SummaryFacts []string   `json:"summary_fact_ids"`
	Skills       []llmSkill `json:"skills"`
	Entries      []llmEntry `json:"entries"`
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
		Language: lang,
		Job:      llmJob{Title: t.job.Title, Company: t.job.Company, Text: text},
		Headline: t.p.Headline,
	}
	if len(t.p.Experience) > 0 {
		req.CurrentTitle = t.p.Experience[0].Title
	}
	for _, b := range doc.Summary {
		req.SummaryFacts = append(req.SummaryFacts, b.FactIDs...)
	}
	for _, s := range t.p.Skills {
		req.Skills = append(req.Skills, llmSkill{Name: s.Name, Aliases: s.Aliases, Evidence: string(s.Evidence)})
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
				le.Facts = append(le.Facts, llmFact{ID: f.ID, Text: f.Text, Skills: f.Skills})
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
func (t *tailor) rewrite(ctx context.Context, doc *Doc, p llm.Provider) error {
	req := t.request(doc)
	payload, err := json.MarshalIndent(req, "", " ")
	if err != nil {
		return err
	}
	system := strings.Replace(systemPrompt, "LANGUAGE", req.Language, 1)
	prompt := "Tailor this resume. Input:\n" + string(payload)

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
			doc.Headline = h
		}
	}

	var summary []Bullet
	for _, b := range reply.Summary {
		b.Text = strings.TrimSpace(b.Text)
		if reason := t.val.Check(b.Text, b.FactIDs, Scope{Summary: true}); reason != "" {
			reject("summary", b.Text, b.FactIDs, reason)
			continue
		}
		summary = append(summary, Bullet{Text: b.Text, FactIDs: b.FactIDs})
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
				e.Line = line
			}
		}

		selected := map[string]Bullet{}
		for _, b := range e.Bullets {
			selected[b.FactIDs[0]] = b
		}
		used := map[string]bool{}
		var out []Bullet
		for _, b := range re.Bullets {
			b.Text = strings.TrimSpace(b.Text)
			reason := t.val.Check(b.Text, b.FactIDs, Scope{Entry: e.ID})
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
