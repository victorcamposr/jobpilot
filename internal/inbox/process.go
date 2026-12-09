package inbox

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strings"
	"time"

	"github.com/victorcamposr/jobpilot/internal/llm"
	"github.com/victorcamposr/jobpilot/internal/store"
)

// Processor classifies the e-mails read, stores the ones about an
// application and moves the application's status.
type Processor struct {
	Store  *store.Store
	LLM    llm.Provider // nil: the rules alone decide
	MaxLLM int          // LLM calls per run (default 12)
	Log    io.Writer
}

// Summary is what a run found.
type Summary struct {
	Read     int // messages in the window
	Relevant int // looked like an application e-mail
	Known    int // stored by an earlier run
	New      int // stored now
	LLMCalls int
	ByKind   map[string]int // of the new ones
	ByAction map[string]int // of the new ones: confirm, owner, ignore
	Changes  []string       // status changes, one line each
}

func (p *Processor) logf(format string, args ...any) {
	if p.Log != nil {
		fmt.Fprintf(p.Log, format+"\n", args...)
	}
}

// Process handles the messages oldest first, so a later e-mail of the same
// process has the last word on the status.
func (p *Processor) Process(ctx context.Context, linker *Linker, msgs []Message) (Summary, error) {
	sum := Summary{Read: len(msgs), ByKind: map[string]int{}, ByAction: map[string]int{}}
	sorted := append([]Message(nil), msgs...)
	sort.SliceStable(sorted, func(i, k int) bool { return sorted[i].At.Before(sorted[k].At) })
	maxLLM := p.MaxLLM
	if maxLLM == 0 {
		maxLLM = 12
	}
	for _, m := range sorted {
		if !linker.Relevant(m) {
			continue
		}
		sum.Relevant++
		from := m.Address
		if from == "" {
			from = m.Sender
		}
		key := store.MailKey(from, m.Subject, m.At)
		known, err := p.Store.InboxKnown(ctx, key)
		if err != nil {
			return sum, err
		}
		if known {
			sum.Known++
			continue
		}
		match := linker.Link(m)
		title := ""
		if match.Job != nil {
			title = match.Job.Title
		}
		v := ClassifyFor(m, title)
		if !v.Decided && p.LLM != nil && worthLLM(m, match) && sum.LLMCalls < maxLLM {
			sum.LLMCalls++
			if lv, err := AskLLM(ctx, p.LLM, m); err == nil {
				v = lv
			} else {
				p.logf("inbox: LLM: %v", err)
			}
		}
		if v.Kind == KindOther && (match.Job == nil || !jobMailRe.MatchString(fold(m.Subject))) {
			// Not about an application after all: a security code, or
			// the marketing of a company applied to.
			continue
		}
		if match.Job == nil && match.Platform == "" && !replyRe.MatchString(fold(m.Subject)) {
			// A job board's newsletter that mentions interviews.
			continue
		}
		rec := store.InboxMessage{
			Key: key, Folder: m.Folder, Sender: m.Sender, Address: m.Address, Subject: m.Subject, ReceivedAt: m.At,
			Platform: match.Platform, Company: match.Company, Kind: v.Kind, Step: v.Step, Ask: v.Ask, Link: v.Link,
			Deadline: v.Deadline, DecidedBy: v.By, Excerpt: cut(strings.Join(strings.Fields(m.Text), " "), 1500),
		}
		act := Decide(m, v, match)
		rec.Action, rec.ActionReason = act.Kind, act.Reason
		if act.Link != "" {
			rec.Link = act.Link
		}
		if match.Job != nil {
			rec.JobID = match.Job.JobID
		}
		if _, created, err := p.Store.SaveInboxMessage(ctx, rec); err != nil {
			return sum, err
		} else if !created {
			sum.Known++
			continue
		}
		sum.New++
		sum.ByKind[v.Kind]++
		if act.Kind != "" {
			sum.ByAction[act.Kind]++
		}
		// A link jobpilot confirms itself and an ignored nudge leave the
		// application where it is.
		if match.Job != nil && act.Kind != ActConfirm && act.Kind != ActIgnore {
			change, err := p.applyStatus(ctx, match.Job, m, v)
			if err != nil {
				return sum, err
			}
			if change != "" {
				sum.Changes = append(sum.Changes, change)
			}
		}
	}
	return sum, nil
}

// worthLLM tells whether an undecided e-mail goes to the LLM: one from a
// hiring platform, or linked to an application and either about it by its
// subject or written from a person's mailbox (not a company's newsletter).
func worthLLM(m Message, match Match) bool {
	if match.Platform != "" {
		return true
	}
	if match.Job == nil {
		return false
	}
	local := m.Address
	if at := strings.LastIndexByte(local, '@'); at >= 0 {
		local = local[:at]
	}
	return jobMailRe.MatchString(fold(m.Subject)) || !bulkSenderRe.MatchString(strings.ToLower(local))
}

// applyStatus moves the application after an e-mail: a rejection keeps it
// applied with a note, a next step waits on the owner, a confirmation
// settles an attempt whose result was unknown. A skipped job keeps its
// status, as do the needs_input and failed ones on a rejection.
func (p *Processor) applyStatus(ctx context.Context, job *store.AppliedJob, m Message, v Verdict) (string, error) {
	day := m.At.Local().Format("2006-01-02")
	var st store.Status
	var note string
	switch v.Kind {
	case KindRejection:
		switch job.Status {
		case store.StatusApplied, store.StatusNeedsOwner, store.StatusNew, store.StatusTailored:
		default:
			return "", nil
		}
		st = store.StatusApplied
		note = fmt.Sprintf("rejected by email %s: %s", day, oneLine(m.Subject))
		if job.Note != "" && !strings.HasPrefix(job.Note, "rejected by email") && !strings.HasPrefix(job.Note, "next step by email") {
			note += " | " + job.Note
		}
	case KindNextStep:
		if job.Status == store.StatusSkipped {
			return "", nil
		}
		st = store.StatusNeedsOwner
		note = fmt.Sprintf("next step by email (%s) %s: %s", v.Step, day, oneLine(v.Ask))
		if v.Link != "" {
			note += " " + v.Link
		}
		if v.Deadline != "" {
			note += " (deadline: " + oneLine(v.Deadline) + ")"
		}
	case KindConfirmation:
		// Settles an attempt whose outcome was unknown, or one made by
		// hand that the queue would otherwise try again.
		switch job.Status {
		case store.StatusNeedsOwner, store.StatusFailed, store.StatusNew, store.StatusTailored:
		default:
			return "", nil
		}
		if strings.HasPrefix(job.Note, "next step by email") {
			return "", nil
		}
		st = store.StatusApplied
		note = fmt.Sprintf("confirmed by email %s: %s", day, oneLine(m.Subject))
	default:
		return "", nil
	}
	note = cut(note, 600)
	if err := p.Store.SetStatus(ctx, job.JobID, st, note); err != nil {
		return "", err
	}
	old := job.Status
	job.Status, job.Note = st, note
	return fmt.Sprintf("#%d %s: %s -> %s (%s)", job.JobID, job.Company, old, st, v.Kind), nil
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

const llmSystem = `You read one e-mail a job applicant received from a company or a hiring platform and say what it is.
Answer with one JSON object and nothing else:
{"kind": "confirmation|rejection|next_step|other", "step": "form|test|schedule|document|other", "ask": "...", "deadline": "..."}
- confirmation: the application was received; a promise to get in touch later is still a confirmation.
- rejection: the company will not move forward with the applicant, or the job is closed.
- next_step: the applicant must act now: fill a form or questionnaire (form), take a test or coding challenge (test),
  pick or confirm an interview time (schedule), send documents (document), anything else (other).
- other: none of these (marketing, job alerts, account notices).
"step" only for next_step, else "". "ask": what they ask the applicant to do, one short sentence in the e-mail's language, "" if nothing.
"deadline": the deadline as written in the e-mail, "" if none.`

// AskLLM classifies an e-mail the rules could not decide. Only the subject
// and the text of the e-mail are sent.
func AskLLM(ctx context.Context, prov llm.Provider, m Message) (Verdict, error) {
	text := m.Text
	if r := []rune(text); len(r) > 5000 {
		text = string(r[:5000])
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	reply, err := prov.Complete(ctx, llmSystem, "Subject: "+m.Subject+"\n\n"+text)
	if err != nil {
		return Verdict{}, err
	}
	raw, err := llm.ExtractJSON(reply)
	if err != nil {
		return Verdict{}, err
	}
	var a struct {
		Kind     string `json:"kind"`
		Step     string `json:"step"`
		Ask      string `json:"ask"`
		Deadline string `json:"deadline"`
	}
	if err := json.Unmarshal([]byte(raw), &a); err != nil {
		return Verdict{}, err
	}
	v := Verdict{Kind: a.Kind, Ask: cut(oneLine(a.Ask), 240), Deadline: cut(oneLine(a.Deadline), 120), Decided: true, By: "llm"}
	switch v.Kind {
	case KindConfirmation, KindRejection, KindOther:
	case KindNextStep:
		switch a.Step {
		case StepForm, StepTest, StepSchedule, StepDocument, StepOther:
			v.Step = a.Step
		default:
			v.Step = StepOther
		}
		v.Link = ActionLink(m.Links, v.Step)
		if v.Ask == "" {
			v.Ask = oneLine(m.Subject)
		}
	default:
		return Verdict{}, fmt.Errorf("unknown kind %q", a.Kind)
	}
	return v, nil
}
