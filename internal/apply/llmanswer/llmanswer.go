// Package llmanswer writes the open text answers of an application form
// ("why do you want to join", "tell us about yourself", a cover letter box)
// with an LLM that sees only the profile facts and the job text. Every answer
// goes through the resume fact validator: a technology, number or seniority
// word the cited facts do not back gets the answer refused, and the question
// stays for the user.
package llmanswer

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/victorcamposr/jobpilot/internal/apply/answer"
	"github.com/victorcamposr/jobpilot/internal/llm"
	"github.com/victorcamposr/jobpilot/internal/match"
	"github.com/victorcamposr/jobpilot/internal/profile"
	"github.com/victorcamposr/jobpilot/internal/resume"
)

// MaxWords is the longest answer accepted.
const MaxWords = 120

// MaxMotivationWords is the longest motivation answer accepted.
const MaxMotivationWords = 90

// maxJobText bounds the job description sent to the LLM.
const maxJobText = 6000

// Refusal is an answer the validator or the LLM turned down.
type Refusal struct {
	Question string
	Reason   string
}

// Answerer implements answer.Answerer for open text questions.
type Answerer struct {
	LLM     llm.Provider
	Profile *profile.Profile
	val     *resume.Validator
	// Refusals lists the questions left for the user, with the reason.
	Refusals []Refusal
}

// New builds an Answerer over a profile.
func New(p llm.Provider, prof *profile.Profile) *Answerer {
	return &Answerer{LLM: p, Profile: prof, val: resume.NewValidator(prof, match.NewVocab(prof))}
}

const system = `You write short answers to job application questions for a candidate.
Rules, all mandatory:
- Use ONLY the candidate facts given, each with an id. Never add a technology, tool, number, year count, employer, title, seniority word or achievement that is not written in the facts you cite.
- You may mention the company and what the job text says about the role, but never claim the candidate has a skill the facts do not show.
- When you use a fact of a personal project, say it was a personal project.
- First person, plain and direct, at most 100 words, no greeting, no sign-off, no lists, no dashes as punctuation.
- Write in the language requested.
- If the facts do not let you answer honestly, refuse.
Reply with JSON only: {"answer": "...", "facts": ["fact-id", ...]} or {"refuse": "why"}.`

const motivationSystem = `You write the candidate's answer to "why do you want to join us / what motivates you" on a job application.
Rules, all mandatory:
- Express genuine interest in the company's product, domain or mission as the job text describes it, in plain words.
- Connect it to the kind of work the candidate does, using ONLY the candidate facts given (each with an id) and citing the ids you use. Cite no fact if you mention none.
- Name a technology, tool or practice only when a fact you cite names it. Never name a technology only because the job text does.
- No numbers, no year counts, no seniority words, no employer or title outside the cited facts, no achievement outside them.
- Never claim to know people at the company, to use its product, or any personal story the facts do not tell.
- When you use a fact of a personal project, say it was a personal project.
- First person, plain and direct, at most 90 words, no greeting, no sign-off, no lists, no dashes as punctuation.
- Write in the language requested.
Reply with JSON only: {"answer": "...", "facts": ["fact-id", ...]} or {"refuse": "why"}.`

const pickSystem = `You choose the candidate's reasons to join a company from a fixed list on a job application.
Rules, all mandatory:
- Pick the options that fit both the job text and the kind of work in the candidate facts: at most 3, or exactly 1 when the question takes one.
- Never pick an option that states a fact about the candidate the facts do not show (knowing people who work there, a referral, using the product).
- Copy each option exactly as written.
Reply with JSON only: {"options": ["...", ...]} or {"refuse": "why"}.`

type reply struct {
	Answer  string   `json:"answer"`
	Facts   []string `json:"facts"`
	Options []string `json:"options"`
	Refuse  string   `json:"refuse"`
}

// claimOption is a reason that states a fact about the candidate rather
// than an interest: never picked.
var claimOption = regexp.MustCompile(`(?i)pessoas que (ja )?trabalham|conhe[cç]o|conhecid|indica[cç]|referr|refer(ence|ral)|friend|amig|know (someone|people)|employees? (i|you) know|j[aá] (uso|utilizo|sou cliente)|i use (your|the) product|customer of`)

// Answer writes an open text answer. ok is false for any other question and
// when the answer is refused (see Refusals).
func (a *Answerer) Answer(ctx context.Context, f answer.Field, job answer.Job) (answer.Answer, bool, error) {
	if a.LLM == nil || a.Profile == nil {
		return answer.Answer{}, false, nil
	}
	motivation := answer.IsMotivation(f.Label)
	if motivation && (f.Kind.Choice() || f.Kind == answer.KindCombobox) && len(f.Options) > 0 {
		return a.pick(ctx, f, job)
	}
	if !answer.IsOpenText(f.Label, f.Kind) {
		return answer.Answer{}, false, nil
	}
	lang := "English"
	if answer.DetectLang(f.Label) == answer.PT {
		lang = "Brazilian Portuguese"
	}
	sys := system
	if motivation {
		sys = motivationSystem
	}
	out, err := a.LLM.Complete(ctx, sys, a.prompt(f, job, lang))
	if err != nil {
		return answer.Answer{}, false, fmt.Errorf("llm answer to %q: %w", f.Label, err)
	}
	text, facts, why := parse(out)
	if why == "" {
		why = a.check(text, facts, motivation)
	}
	if why != "" {
		a.Refusals = append(a.Refusals, Refusal{Question: f.Label, Reason: why})
		return answer.Answer{}, false, nil
	}
	return answer.Answer{Value: text, Source: "llm from facts " + strings.Join(facts, ",")}, true, nil
}

func parse(out string) (text string, facts []string, why string) {
	raw, err := llm.ExtractJSON(out)
	if err != nil {
		return "", nil, "no JSON in the LLM reply"
	}
	var r reply
	if err := json.Unmarshal([]byte(raw), &r); err != nil {
		return "", nil, "bad JSON in the LLM reply"
	}
	if r.Refuse != "" {
		return "", nil, "the LLM refused: " + r.Refuse
	}
	return strings.TrimSpace(r.Answer), r.Facts, ""
}

// check returns why an answer is refused, or "". A motivation answer may
// cite no fact: then it may not name any technology, number or seniority.
func (a *Answerer) check(text string, facts []string, motivation bool) string {
	if text == "" {
		return "empty answer"
	}
	limit := MaxWords
	if motivation {
		limit = MaxMotivationWords
	}
	if n := len(strings.Fields(text)); n > limit {
		return fmt.Sprintf("%d words, more than %d", n, limit)
	}
	if strings.ContainsAny(text, "—–") {
		return "uses a dash as punctuation"
	}
	// Summary scope: a studying skill named is a claim, and a project fact
	// must be called a project.
	return a.val.Check(text, facts, resume.Scope{Summary: true, NoFactsOK: motivation})
}

// pick chooses the reasons of a motivation question that has fixed options.
func (a *Answerer) pick(ctx context.Context, f answer.Field, job answer.Job) (answer.Answer, bool, error) {
	var b strings.Builder
	b.WriteString(a.prompt(f, job, "the language of the options"))
	one := f.Kind != answer.KindCheckbox || len(f.Options) < 2
	if one {
		b.WriteString("\nPick exactly 1 option.\n")
	} else {
		b.WriteString("\nPick 1 to 3 options.\n")
	}
	b.WriteString("Options:\n")
	for _, o := range f.Options {
		b.WriteString("- " + o + "\n")
	}
	out, err := a.LLM.Complete(ctx, pickSystem, b.String())
	if err != nil {
		return answer.Answer{}, false, fmt.Errorf("llm pick for %q: %w", f.Label, err)
	}
	refuse := func(why string) (answer.Answer, bool, error) {
		a.Refusals = append(a.Refusals, Refusal{Question: f.Label, Reason: why})
		return answer.Answer{}, false, nil
	}
	raw, err := llm.ExtractJSON(out)
	if err != nil {
		return refuse("no JSON in the LLM reply")
	}
	var r reply
	if err := json.Unmarshal([]byte(raw), &r); err != nil {
		return refuse("bad JSON in the LLM reply")
	}
	if r.Refuse != "" {
		return refuse("the LLM refused: " + r.Refuse)
	}
	var picked []string
	seen := map[string]bool{}
	for _, want := range r.Options {
		for _, o := range f.Options {
			if strings.EqualFold(strings.TrimSpace(want), strings.TrimSpace(o)) && !seen[o] {
				if claimOption.MatchString(answer.Fold(o)) {
					return refuse(fmt.Sprintf("picked %q, a claim about the candidate", o))
				}
				seen[o] = true
				picked = append(picked, o)
			}
		}
	}
	switch {
	case len(picked) == 0:
		return refuse("no listed option picked")
	case one && len(picked) > 1:
		picked = picked[:1]
	case len(picked) > 3:
		picked = picked[:3]
	}
	src := "llm motivation pick"
	if one {
		return answer.Answer{Value: picked[0], Source: src}, true, nil
	}
	return answer.Answer{Values: picked, Source: src}, true, nil
}

func (a *Answerer) prompt(f answer.Field, job answer.Job, lang string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Question: %s\nAnswer language: %s\n\n", f.Label, lang)
	fmt.Fprintf(&b, "Job: %s at %s\n", job.Title, job.Company)
	desc := job.Description
	if len(desc) > maxJobText {
		desc = desc[:maxJobText]
		for !utf8.ValidString(desc) {
			desc = desc[:len(desc)-1]
		}
	}
	fmt.Fprintf(&b, "Job text:\n%s\n\nCandidate facts:\n", desc)
	p := a.Profile
	for _, e := range p.Experience {
		fmt.Fprintf(&b, "Role %s at %s (%s to %s):\n", e.Title, e.Company, e.Start, orNow(e.End))
		for _, ft := range e.Facts {
			fmt.Fprintf(&b, "- [%s] %s (skills: %s)\n", ft.ID, ft.Text, strings.Join(ft.Skills, ", "))
		}
	}
	for _, pr := range p.Projects {
		fmt.Fprintf(&b, "Personal project %s:\n", pr.Name)
		for _, ft := range pr.Facts {
			fmt.Fprintf(&b, "- [%s] %s (skills: %s)\n", ft.ID, ft.Text, strings.Join(ft.Skills, ", "))
		}
	}
	return b.String()
}

func orNow(end string) string {
	if end == "" {
		return "now"
	}
	return end
}
