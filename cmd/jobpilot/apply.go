package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/go-rod/rod"

	"github.com/victorcamposr/jobpilot/internal/apply"
	"github.com/victorcamposr/jobpilot/internal/apply/answer"
	"github.com/victorcamposr/jobpilot/internal/apply/llmanswer"
	"github.com/victorcamposr/jobpilot/internal/browser"
	"github.com/victorcamposr/jobpilot/internal/guard"
	"github.com/victorcamposr/jobpilot/internal/llm"
	"github.com/victorcamposr/jobpilot/internal/login"
	"github.com/victorcamposr/jobpilot/internal/match"
	"github.com/victorcamposr/jobpilot/internal/profile"
	"github.com/victorcamposr/jobpilot/internal/redirect"
	"github.com/victorcamposr/jobpilot/internal/source"
	"github.com/victorcamposr/jobpilot/internal/store"
)

func settingsPath(dir string) string { return filepath.Join(dir, "settings.yaml") }

// jobFiles returns the documents to upload: the tailored ones in
// out/<job-id>/ when present and not older than the profile, else the
// defaults from settings.yaml.
func jobFiles(dir string, id int64, s guard.Settings) (pdf, docx, cover string) {
	out := filepath.Join(dir, "out", strconv.FormatInt(id, 10))
	pick := func(name, fallback string) string {
		p := filepath.Join(out, name)
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p
		}
		if ext := filepath.Ext(name); ext == ".pdf" || ext == ".docx" {
			if f := tailoredFile(dir, id, ext); f != "" {
				return f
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
	m, err := browserMode()
	if err != nil {
		return err
	}
	e, err := openEnv(ctx)
	if err != nil {
		return err
	}
	defer e.store.Close()
	ap, err := newApplier(ctx, e, applyOptions{DryRun: *dry, NoWait: *noWait, NoLLM: *noLLM, Mode: m}, out)
	if err != nil {
		return err
	}
	defer ap.Close()
	res, err := ap.Apply(ctx, id)
	if res != nil {
		printResult(out, *res)
		ap.printRefusals()
	}
	return err
}

// applyOptions configures an applier.
type applyOptions struct {
	DryRun bool // never submit, whatever settings.yaml says
	NoWait bool // skip the pause between applications
	NoLLM  bool
	Mode   browser.Mode
}

// applier applies to jobs one after the other on one browser.
type applier struct {
	e        *env
	o        applyOptions
	out      io.Writer
	p        *profile.Profile
	a        *profile.Answers
	settings guard.Settings
	guard    *guard.Guard
	pacer    *guard.Pacer
	llm      *llmanswer.Answerer
	b        *browser.Browser
	short    *redirect.Resolver
	employer *source.EmployerFinder
}

// accountPlatforms apply with the owner's account: every application there
// is seen together, so they keep the pause between applications.
var accountPlatforms = map[string]bool{"linkedin": true, "gupy": true, "solides": true}

// samePace reports whether the pause between applications holds from the
// last attempt to the next: the same platform with an account, or the same
// company's board. Careers sites of two companies never see each other.
func samePace(last store.LastApply, platform, company string) bool {
	if last.Platform != platform {
		return false
	}
	return accountPlatforms[platform] || store.CompanyKey(last.Company) == store.CompanyKey(company)
}

// postingClosed is apply.PostingClosed (a variable for the tests).
var postingClosed = apply.PostingClosed

// errNoAdapter is returned for a job whose apply page no adapter handles.
var errNoAdapter = errors.New("needs_adapter")

func newApplier(ctx context.Context, e *env, o applyOptions, out io.Writer) (*applier, error) {
	p, a, err := profile.Load(e.dir)
	if err != nil {
		return nil, err
	}
	settings, err := guard.LoadSettings(settingsPath(e.dir))
	if err != nil {
		return nil, err
	}
	ap := &applier{e: e, o: o, out: out, p: p, a: a, settings: settings,
		guard: &guard.Guard{Settings: settings, Store: e.store}, pacer: guard.NewPacer(settings.Pacing),
		short: redirect.New(source.UserAgent), employer: &source.EmployerFinder{Client: source.NewClient()}}
	if !o.NoLLM {
		cfg, err := llm.LoadConfig(settingsPath(e.dir))
		if err != nil {
			return nil, err
		}
		prov, _, err := newProvider(cfg)
		if err != nil {
			fmt.Fprintf(out, "warning: no LLM (%v); open text questions stay for you\n", err)
		} else {
			ap.llm = llmanswer.New(prov, p)
		}
	}
	return ap, nil
}

// browser starts the browser on first use.
func (ap *applier) browser(ctx context.Context) (*browser.Browser, error) {
	if ap.b != nil {
		return ap.b, nil
	}
	b, err := browser.Launch(ctx, browser.Options{Home: ap.e.dir, Mode: ap.o.Mode})
	if err != nil {
		return nil, err
	}
	ap.b = b
	return b, nil
}

// page opens a page on the applier's browser (fetch shares it).
func (ap *applier) page(ctx context.Context) (*rod.Page, func(), error) {
	b, err := ap.browser(ctx)
	if err != nil {
		return nil, nil, err
	}
	p, err := b.NewPage()
	if err != nil {
		return nil, nil, err
	}
	return p, func() { _ = p.Close() }, nil
}

// mailbox reads e-mail codes from Outlook web in the applier's browser.
func (ap *applier) mailbox() apply.CodeReader {
	if ap.b == nil {
		return nil
	}
	m := &login.Mailbox{Browser: ap.b}
	if c, err := secretStore().Get("outlook"); err == nil {
		m.Account = c.User
	}
	return mailCodes{m}
}

// mailCodes adapts login.Mailbox to apply.CodeReader.
type mailCodes struct{ m *login.Mailbox }

func (w mailCodes) EmailCode(ctx context.Context, from *regexp.Regexp, since time.Time, length int) (string, error) {
	code, err := w.m.CodeOfLength(ctx, from, since, length)
	switch {
	case errors.Is(err, login.ErrMailSignedOut):
		return "", errors.New("outlook not logged in")
	case errors.Is(err, login.ErrWrongMailbox):
		return "", errors.New("outlook signed in to another account")
	}
	return code, err
}

// signIn signs in to a site in the apply tab (Gupy's session cookie ends
// with the browser, so every run signs in again).
func (ap *applier) signIn(site string) func(ctx context.Context, page *rod.Page) error {
	return func(ctx context.Context, page *rod.Page) error {
		s, ok := login.Get(site)
		if !ok {
			return fmt.Errorf("no sign-in for %s", site)
		}
		env := &login.Env{Browser: ap.b, Secrets: secretStore(), Guard: ap.guard, Pacer: ap.pacer,
			ShotDir: filepath.Join(ap.e.dir, "out", "login"), Mail: &login.Mailbox{Browser: ap.b},
			Log: func(format string, a ...any) { fmt.Fprintf(ap.out, "  "+format+"\n", a...) }}
		if c, err := secretStore().Get("outlook"); err == nil {
			env.Mail.Account = c.User
		}
		r := login.RunOn(ctx, env, s, page)
		switch r.Status {
		case login.StatusAlready, login.StatusSignedIn:
			fmt.Fprintf(ap.out, "%s: %s\n", site, r.Status)
			return nil
		}
		if r.Screenshot != "" {
			return fmt.Errorf("%s: %s (screenshot %s)", r.Status, r.Detail, r.Screenshot)
		}
		return fmt.Errorf("%s: %s", r.Status, r.Detail)
	}
}

// Close stops the browser.
func (ap *applier) Close() {
	if ap.b != nil {
		_ = ap.b.Close()
		ap.b = nil
	}
}

func (ap *applier) printRefusals() {
	if ap.llm == nil {
		return
	}
	for _, r := range ap.llm.Refusals {
		fmt.Fprintf(ap.out, "LLM answer refused for %q: %s\n", cut(r.Question, 60), r.Reason)
	}
	ap.llm.Refusals = nil
}

// Platform returns the adapter for a job, or errNoAdapter.
func adapterFor(job store.JobRecord) (apply.Adapter, error) {
	ad, ok := apply.For(job.ApplyURL)
	if !ok {
		var names []string
		for _, x := range apply.Adapters() {
			names = append(names, x.Name())
		}
		return nil, fmt.Errorf("job %d: %w: no adapter for %s (adapters: %s)", job.ID, errNoAdapter, job.ApplyURL, strings.Join(names, ", "))
	}
	return ad, nil
}

// resolveShort replaces a short apply link (grnh.se, lnkd.in) with the page
// it leads to, in the job and in the store, so the adapter of the real site
// is chosen. Only the redirect is read; a failure keeps the short link.
func (ap *applier) resolveShort(ctx context.Context, job *store.JobRecord) {
	if ap.short == nil || !ap.short.IsShort(job.ApplyURL) {
		return
	}
	to, err := ap.short.Resolve(ctx, job.ApplyURL)
	if err != nil {
		fmt.Fprintf(ap.out, "job %d: %v\n", job.ID, err)
		return
	}
	fmt.Fprintf(ap.out, "job %d: %s leads to %s\n", job.ID, job.ApplyURL, to)
	if err := ap.e.store.SetApplyURL(ctx, job.ID, to); err != nil {
		fmt.Fprintf(ap.out, "warning: job %d: %v\n", job.ID, err)
	}
	job.ApplyURL = to
}

// resolveEmployer replaces a job board's own posting link (Himalayas, We
// Work Remotely, RemoteOK, Remotive) with the employer's apply page when the
// board page links to one or the company's public ATS board has the same
// title. A failure keeps the board link.
func (ap *applier) resolveEmployer(ctx context.Context, job *store.JobRecord) {
	if ap.employer == nil || !store.AggregatorURL(job.ApplyURL) {
		return
	}
	to, how, err := ap.employer.Find(ctx, job.ApplyURL, job.Company, job.Title)
	if err != nil {
		// The board may refuse plain HTTP (Himalayas: 403): read its
		// apply button in the robot browser.
		if to, err = ap.employerInBrowser(ctx, job); err == nil {
			how = "apply button of the board page"
		}
	}
	if err != nil {
		fmt.Fprintf(ap.out, "job %d: %s: %v\n", job.ID, job.ApplyURL, err)
		return
	}
	fmt.Fprintf(ap.out, "job %d: employer apply page %s (%s)\n", job.ID, to, how)
	if err := ap.e.store.SetApplyURL(ctx, job.ID, to); err != nil {
		fmt.Fprintf(ap.out, "warning: job %d: %v\n", job.ID, err)
	}
	job.ApplyURL = to
	ap.resolveShort(ctx, job)
}

// Apply applies to one job. The result is nil when the guard or a missing
// adapter stopped it before the browser.
func (ap *applier) Apply(ctx context.Context, id int64) (*apply.Result, error) {
	e, out := ap.e, ap.out
	job, err := e.store.Job(ctx, id)
	if err != nil {
		return nil, err
	}
	ap.resolveShort(ctx, &job)
	ap.resolveEmployer(ctx, &job)
	ad, err := adapterFor(job)
	if err != nil {
		return nil, err
	}
	platform := ad.Name()
	dryRun := ap.o.DryRun || !ap.settings.IsLive(platform)
	if err := ap.guard.Allow(ctx, platform); err != nil {
		return nil, err
	}
	if closed, _ := postingClosed(ctx, job.ApplyURL); closed {
		// Gone from the board's API: no browser, no wait, never again.
		_ = e.store.SetStatus(context.WithoutCancel(ctx), id, store.StatusSkipped, store.NotAFitPrefix+"closed posting")
		return nil, fmt.Errorf("job %d: %w: the board's public API no longer lists %s", id, apply.ErrClosed, job.ApplyURL)
	}
	if !ap.o.NoWait {
		if last, err := e.store.LastApplyRun(ctx); err == nil && !last.At.IsZero() && samePace(last, platform, job.Company) {
			if wait := ap.pacer.ApplicationDelay() - time.Since(last.At); wait > 0 {
				fmt.Fprintf(out, "waiting %s since the last application on %s\n", wait.Round(time.Second), platform)
				if err := guard.Sleep(ctx, wait); err != nil {
					return nil, err
				}
			}
		}
	}

	pdf, docx, cover := jobFiles(e.dir, id, ap.settings)
	if pdf == "" && docx == "" {
		fmt.Fprintln(out, "warning: no resume found (out/<id>/resume.pdf|docx or resume_default_* in settings.yaml); the upload stays empty")
	}
	in := apply.Input{
		Job: apply.Job{ApplyURL: job.ApplyURL, Job: answer.Job{ID: id, Company: job.Company, Title: job.Title,
			Location: job.Location, Description: job.Description, Salary: job.Salary, Contract: job.Contract,
			Junior: match.IsJunior(job.Job)}},
		Profile: ap.p, Answers: ap.a, ResumePDF: pdf, ResumeDOCX: docx, CoverLetter: cover, ResumeDefault: ap.settings.ResumeDefaultPDF,
		DryRun: dryRun, Screenshot: apply.ScreenshotPath(e.dir, id, platform), Pacer: ap.pacer,
		RenderTimeout: ap.settings.RenderTimeout(),
	}
	if ap.llm != nil {
		in.Fallback = ap.llm
	}
	mode := "dry run"
	if !dryRun {
		mode = "LIVE"
	}
	fmt.Fprintf(out, "job %d: %s at %s via %s (%s)\n", id, job.Title, job.Company, platform, mode)

	page, closePage, err := ap.page(ctx)
	if err != nil {
		return nil, err
	}
	defer closePage()
	in.Mail = ap.mailbox()
	if platform == "gupy" || platform == "solides" {
		in.SignIn = ap.signIn(platform)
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
		return &res, err
	}
	switch res.Status {
	case apply.StatusChallenge:
		until, err := ap.guard.Trip(context.WithoutCancel(ctx), platform, *res.Challenge)
		if err != nil {
			return &res, err
		}
		fmt.Fprintf(out, "%s paused until %s\n", platform, until.Format("2006-01-02 15:04"))
	case apply.StatusNeedsInput:
		_ = e.store.SetStatus(ctx, id, store.StatusNeedsInput, res.Note)
		if n, err := saveQuestions(e.dir, job, res); err != nil {
			fmt.Fprintf(out, "warning: could not save the questions: %v\n", err)
		} else if n > 0 {
			fmt.Fprintf(out, "%d question(s) for answers.yaml custom saved in %s\n", n, questionsPath(e.dir))
		}
	case apply.StatusNeedsOwner:
		_ = e.store.SetStatus(context.WithoutCancel(ctx), id, store.StatusNeedsOwner, res.Note)
	case apply.StatusSubmitted:
		_ = e.store.SetStatus(context.WithoutCancel(ctx), id, store.StatusApplied, platform+": submitted "+time.Now().UTC().Format(time.RFC3339))
	case apply.StatusAlreadyApplied:
		_ = e.store.SetStatus(ctx, id, store.StatusApplied, platform+": applied before")
	}
	if errors.Is(applyErr, apply.ErrClosed) {
		// The board says the posting is gone: never try it again.
		_ = e.store.SetStatus(context.WithoutCancel(ctx), id, store.StatusSkipped, store.NotAFitPrefix+"closed posting")
	}
	if applyErr != nil && !errors.Is(applyErr, apply.ErrChallenge) {
		return &res, applyErr
	}
	return &res, nil
}

func printResult(out io.Writer, r apply.Result) {
	fmt.Fprintf(out, "\nstatus: %s\nform:   %s\n", r.Status, r.URL)
	if r.RenderS > 0 {
		fmt.Fprintf(out, "form shown %.1fs after the page loaded\n", r.RenderS)
	}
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
			fmt.Fprintf(tw, "%s\t%s\t%s\n", cut(f.Label, 60), cut(oneLine(f.Masked()), 70), f.Source)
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
			fmt.Fprintf(tw, "%s\t%v\t%s\n", cut(q.Label, 60), q.Required, apply.MaskText(note))
		}
	}
	tw.Flush()
	if r.Note != "" {
		fmt.Fprintf(out, "\nnote: %s\n", apply.MaskText(r.Note))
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
