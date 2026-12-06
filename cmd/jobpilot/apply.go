package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/victorcamposr/jobpilot/internal/apply"
	"github.com/victorcamposr/jobpilot/internal/apply/answer"
	"github.com/victorcamposr/jobpilot/internal/apply/llmanswer"
	"github.com/victorcamposr/jobpilot/internal/browser"
	"github.com/victorcamposr/jobpilot/internal/guard"
	"github.com/victorcamposr/jobpilot/internal/llm"
	"github.com/victorcamposr/jobpilot/internal/profile"
	"github.com/victorcamposr/jobpilot/internal/store"
)

func settingsPath(dir string) string { return filepath.Join(dir, "settings.yaml") }

// jobFiles returns the documents to upload: the tailored ones in
// out/<job-id>/ when present, else the defaults from settings.yaml.
func jobFiles(dir string, id int64, s guard.Settings) (pdf, docx, cover string) {
	out := filepath.Join(dir, "out", strconv.FormatInt(id, 10))
	pick := func(name, fallback string) string {
		p := filepath.Join(out, name)
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p
		}
		// `tailor` names its outputs First-Last-CV-company.pdf|docx.
		if ext := filepath.Ext(name); ext == ".pdf" || ext == ".docx" {
			if m, _ := filepath.Glob(filepath.Join(out, "*-CV-*"+ext)); len(m) > 0 {
				return m[0]
			}
		}
		if fallback != "" {
			if st, err := os.Stat(fallback); err == nil && !st.IsDir() {
				return fallback
			}
		}
		return ""
	}
	return pick("resume.pdf", s.ResumeDefaultPDF), pick("resume.docx", s.ResumeDefaultDOCX), pick("cover_letter.txt", "")
}

func cmdApply(ctx context.Context, args []string, out io.Writer) error {
	fs := newFlags("apply")
	dry := fs.Bool("dry-run", false, "fill the form and take a screenshot, never submit")
	browserMode := browserFlags(fs)
	noWait := fs.Bool("no-wait", false, "skip the pause between two applications")
	noLLM := fs.Bool("no-llm", false, "leave open text questions (why us, about you) for you instead of asking the LLM")
	id, err := parseIDArg(fs, args)
	if err != nil {
		return err
	}
	e, err := openEnv(ctx)
	if err != nil {
		return err
	}
	defer e.store.Close()
	p, a, err := profile.Load(e.dir)
	if err != nil {
		return err
	}
	settings, err := guard.LoadSettings(settingsPath(e.dir))
	if err != nil {
		return err
	}
	job, err := e.store.Job(ctx, id)
	if err != nil {
		return err
	}
	ad, ok := apply.For(job.ApplyURL)
	if !ok {
		var names []string
		for _, x := range apply.Adapters() {
			names = append(names, x.Name())
		}
		return fmt.Errorf("job %d: no adapter for %s (adapters: %s)", id, job.ApplyURL, strings.Join(names, ", "))
	}
	platform := ad.Name()
	dryRun := *dry || !settings.IsLive(platform)

	g := &guard.Guard{Settings: settings, Store: e.store}
	if err := g.Allow(ctx, platform); err != nil {
		return err
	}
	pacer := guard.NewPacer(settings.Pacing)
	if !*noWait {
		if last, err := e.store.LastApplyRun(ctx); err == nil && !last.IsZero() {
			if wait := pacer.ApplicationDelay() - time.Since(last); wait > 0 {
				fmt.Fprintf(out, "waiting %s since the last application\n", wait.Round(time.Second))
				if err := guard.Sleep(ctx, wait); err != nil {
					return err
				}
			}
		}
	}

	pdf, docx, cover := jobFiles(e.dir, id, settings)
	if pdf == "" && docx == "" {
		fmt.Fprintln(out, "warning: no resume found (out/<id>/resume.pdf|docx or resume_default_* in settings.yaml); the upload stays empty")
	}
	in := apply.Input{
		Job: apply.Job{ApplyURL: job.ApplyURL, Job: answer.Job{ID: id, Company: job.Company, Title: job.Title,
			Location: job.Location, Description: job.Description, Salary: job.Salary, Contract: job.Contract}},
		Profile: p, Answers: a, ResumePDF: pdf, ResumeDOCX: docx, CoverLetter: cover,
		DryRun: dryRun, Screenshot: apply.ScreenshotPath(e.dir, id, platform), Pacer: pacer,
	}

	var llmAns *llmanswer.Answerer
	if !*noLLM {
		cfg, err := llm.LoadConfig(settingsPath(e.dir))
		if err != nil {
			return err
		}
		prov, _, err := newProvider(cfg)
		if err != nil {
			fmt.Fprintf(out, "warning: no LLM (%v); open text questions stay for you\n", err)
		} else {
			llmAns = llmanswer.New(prov, p)
			in.Fallback = llmAns
		}
	}

	mode := "dry run"
	if !dryRun {
		mode = "LIVE"
	}
	fmt.Fprintf(out, "job %d: %s at %s via %s (%s)\n", id, job.Title, job.Company, platform, mode)

	m, err := browserMode()
	if err != nil {
		return err
	}
	b, err := browser.Launch(ctx, browser.Options{Home: e.dir, Mode: m})
	if err != nil {
		return err
	}
	defer b.Close()
	page, err := b.NewPage()
	if err != nil {
		return err
	}
	res, applyErr := ad.Apply(ctx, page, in)
	if res.Adapter == "" {
		res.Adapter = platform
	}
	if applyErr != nil && res.Note == "" {
		res.Note = applyErr.Error()
	}

	detail, _ := json.Marshal(res)
	if _, err := e.store.RecordApplyRun(context.WithoutCancel(ctx), store.ApplyRun{JobID: id, Platform: platform, Live: !dryRun,
		Status: string(res.Status), Detail: detail, Screenshot: res.Screenshot}); err != nil {
		return err
	}
	switch res.Status {
	case apply.StatusChallenge:
		until, err := g.Trip(context.WithoutCancel(ctx), platform, *res.Challenge)
		if err != nil {
			return err
		}
		fmt.Fprintf(out, "%s paused until %s\n", platform, until.Format("2006-01-02 15:04"))
	case apply.StatusNeedsInput:
		_ = e.store.SetStatus(ctx, id, store.StatusNeedsInput, res.Note)
	case apply.StatusSubmitted:
		_ = e.store.SetStatus(ctx, id, store.StatusApplied, platform)
	}
	printResult(out, res)
	if llmAns != nil {
		for _, r := range llmAns.Refusals {
			fmt.Fprintf(out, "LLM answer refused for %q: %s\n", cut(r.Question, 60), r.Reason)
		}
	}
	if applyErr != nil && !errors.Is(applyErr, apply.ErrChallenge) {
		return applyErr
	}
	return nil
}

func printResult(out io.Writer, r apply.Result) {
	fmt.Fprintf(out, "\nstatus: %s\nform:   %s\n", r.Status, r.URL)
	if r.Challenge != nil {
		fmt.Fprintf(out, "challenge: %s (%s)\n", r.Challenge.Kind, r.Challenge.Reason)
	}
	if len(r.Instructions) > 0 {
		for _, i := range r.Instructions {
			fmt.Fprintf(out, "instruction in the posting: %q -> token %q\n", i.Sentence, i.Token)
		}
	}
	tw := tabwriter.NewWriter(out, 0, 2, 2, ' ', 0)
	if len(r.Filled) > 0 {
		fmt.Fprintln(tw, "\nFILLED\tVALUE\tFROM")
		for _, f := range r.Filled {
			fmt.Fprintf(tw, "%s\t%s\t%s\n", cut(f.Label, 60), cut(oneLine(f.Value), 70), f.Source)
		}
	}
	if len(r.Skipped) > 0 {
		fmt.Fprintln(tw, "\nLEFT EMPTY\tWHY\t")
		for _, f := range r.Skipped {
			fmt.Fprintf(tw, "%s\t%s\t\n", cut(f.Label, 60), f.Source)
		}
	}
	if len(r.Unanswered) > 0 {
		fmt.Fprintln(tw, "\nUNANSWERED\tREQUIRED\tNOTE")
		for _, q := range r.Unanswered {
			note := q.Note
			if note == "" && len(q.Options) > 0 {
				note = "options: " + cut(strings.Join(q.Options, " | "), 80)
			}
			fmt.Fprintf(tw, "%s\t%v\t%s\n", cut(q.Label, 60), q.Required, note)
		}
	}
	tw.Flush()
	if r.Note != "" {
		fmt.Fprintf(out, "\nnote: %s\n", r.Note)
	}
	if r.Screenshot != "" {
		fmt.Fprintf(out, "screenshot: %s\n", r.Screenshot)
	}
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

// parseIDArg parses flags and one job id given before or after them.
func parseIDArg(fs interface {
	Parse([]string) error
	Args() []string
}, args []string) (int64, error) {
	var pos []string
	var flags []string
	for _, a := range args {
		if strings.HasPrefix(a, "-") {
			flags = append(flags, a)
		} else {
			pos = append(pos, a)
		}
	}
	if err := fs.Parse(flags); err != nil {
		return 0, err
	}
	if len(pos) != 1 {
		return 0, fmt.Errorf("give one job id: %w", errUsage)
	}
	id, err := strconv.ParseInt(pos[0], 10, 64)
	if err != nil {
		return 0, fmt.Errorf("bad job id %q", pos[0])
	}
	return id, nil
}
