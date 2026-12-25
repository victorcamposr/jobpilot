package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"text/tabwriter"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/victorcamposr/jobpilot/internal/apply"
	"github.com/victorcamposr/jobpilot/internal/browser"
	"github.com/victorcamposr/jobpilot/internal/guard"
	"github.com/victorcamposr/jobpilot/internal/linkedin"
	"github.com/victorcamposr/jobpilot/internal/llm"
	"github.com/victorcamposr/jobpilot/internal/resume"
	"github.com/victorcamposr/jobpilot/internal/store"
)

// runSettings is the run: block of settings.yaml.
type runSettings struct {
	MinScore int `yaml:"min_score"` // jobs below it are left alone
	Top      int `yaml:"top"`       // applications per run
	// PerCompany is how many jobs of one company are applied to (0: no
	// limit). The others wait while that one can still be applied to.
	PerCompany int `yaml:"per_company"`
	// TailorWorkers tailor the next picked jobs while one is applied to.
	TailorWorkers int `yaml:"tailor_workers"`
	// MaxFailures is how many live attempts in a row may fail the same way
	// before the job is given up (0: never).
	MaxFailures int `yaml:"max_failures"`
}

func loadRunSettings(path string) (runSettings, error) {
	s := runSettings{MinScore: 45, Top: 3, PerCompany: 1, TailorWorkers: 3, MaxFailures: 3}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	var top struct {
		Run *runSettings `yaml:"run"`
	}
	top.Run = &s
	if err := yaml.Unmarshal(data, &top); err != nil {
		return s, fmt.Errorf("%s: %w", filepath.Base(path), err)
	}
	if s.MinScore < 0 || s.MinScore > 100 || s.Top < 1 || s.PerCompany < 0 || s.TailorWorkers < 1 || s.MaxFailures < 0 {
		return s, fmt.Errorf("settings.yaml run: min_score must be 0-100, top and tailor_workers at least 1, per_company and max_failures 0 or more")
	}
	return s, nil
}

// runRow is one line of the run summary.
type runRow struct {
	id         int64
	score      int
	job        string
	channel    string
	result     string
	screenshot string
}

func cmdRun(ctx context.Context, args []string, out io.Writer) error {
	fs := newFlags("run")
	dry := fs.Bool("dry-run", false, "dry run everywhere: fill the forms, never submit")
	top := fs.Int("top", 0, "applications in this run (default: run.top of settings.yaml, else 3)")
	minScore := fs.Int("min-score", -1, "lowest score to apply to (default: run.min_score, else 45)")
	only := fs.String("source", "", "fetch and apply only to jobs seen on this source (e.g. linkedin)")
	noFetch := fs.Bool("no-fetch", false, "skip the fetch and use the stored jobs")
	noLLM := fs.Bool("no-llm", false, "no LLM: plain tailoring and open text questions left for you")
	noWait := fs.Bool("no-wait", false, "skip the pause between two applications")
	plan := fs.Bool("plan", false, "print the jobs the run would apply to, then stop")
	browserMode := browserFlags(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	mode, err := browserMode()
	if err != nil {
		return err
	}
	e, err := openEnv(ctx)
	if err != nil {
		return err
	}
	defer e.store.Close()
	// Two runs never overlap (the schedule and a run by hand).
	lock, err := browser.AcquireLock(filepath.Join(e.dir, "run.lock"))
	if err != nil {
		if errors.Is(err, browser.ErrLocked) {
			return fmt.Errorf("another jobpilot run is going on (%w)", err)
		}
		return err
	}
	defer lock.Release()
	logFile, err := openRunLog(e.dir, time.Now())
	if err != nil {
		return err
	}
	defer logFile.Close()
	out = io.MultiWriter(out, logFile)
	fmt.Fprintf(out, "== jobpilot run %s %s\n", time.Now().Format(time.RFC3339), strings.Join(args, " "))
	rs, err := loadRunSettings(settingsPath(e.dir))
	if err != nil {
		return err
	}
	if *top > 0 {
		rs.Top = *top
	}
	if *minScore >= 0 {
		rs.MinScore = *minScore
	}

	ap, err := newApplier(ctx, e, applyOptions{DryRun: *dry, NoWait: *noWait, NoLLM: *noLLM, Mode: mode}, out)
	if err != nil {
		return err
	}
	defer ap.Close()

	scored := false // a fetch scores every stored job
	if !*noFetch {
		if _, err := fetchJobs(ctx, e, fetchOptions{Only: *only, Mode: mode, Page: ap.page}, out); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			fmt.Fprintf(out, "warning: fetch: %v (going on with the stored jobs)\n", err)
		} else {
			scored = true
		}
	}
	if !scored {
		jobs, err := e.store.Jobs(ctx)
		if err != nil {
			return err
		}
		if _, err := e.rescore(ctx, jobs); err != nil {
			return err
		}
	}

	// The questions of jobs that no longer wait for an answer go.
	if waiting, err := e.store.List(ctx, store.ListFilter{MinScore: math.MinInt32, Status: store.StatusNeedsInput}); err != nil {
		return err
	} else if n, err := pruneQuestions(e.dir, waitingJobs(waiting)); err != nil {
		fmt.Fprintf(out, "warning: %s: %v\n", filepath.Base(questionsPath(e.dir)), err)
	} else if n > 0 {
		fmt.Fprintf(out, "%d question(s) of jobs no longer waiting removed from questions.yaml\n", n)
	}

	picked, skipped, err := pickJobs(ctx, e, ap, rs, *only)
	if err != nil {
		return err
	}
	if len(picked) == 0 {
		fmt.Fprintf(out, "nothing to apply to: no job with score >= %d that was not applied to (or every platform is paused or capped)\n", rs.MinScore)
		printRunRows(out, skipped)
		return printNoAdapter(ctx, e, rs, *only, out)
	}

	if *plan {
		for i := range picked {
			picked[i].result = "would apply"
		}
		printRunRows(out, append(picked, skipped...))
		return printNoAdapter(ctx, e, rs, *only, out)
	}

	opts, model, err := runTailorOptions(e, *noLLM)
	if err != nil {
		return err
	}
	bin, binErr := findBrowser()
	// The next jobs are tailored while one is applied to.
	pool := startTailors(ctx, len(picked), rs.TailorWorkers, func(ctx context.Context, i int) (string, error) {
		if tailored(e.dir, picked[i].id) {
			return "", nil
		}
		return tailorJob(ctx, e, picked[i].id, opts, model, bin, binErr)
	})
	defer pool.stop()
	var rows []runRow
	for i, row := range picked {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		started := time.Now()
		t, err := pool.wait(ctx, i)
		if err != nil {
			return err
		}
		switch {
		case t.err != nil:
			if ctx.Err() != nil {
				return ctx.Err()
			}
			fmt.Fprintf(out, "job %d: tailoring failed (%v); applying with the default resume\n", row.id, t.err)
		case t.line != "":
			fmt.Fprintln(out, t.line)
		}
		res, err := ap.Apply(ctx, row.id)
		if res != nil {
			printResult(out, *res)
			ap.printRefusals()
			row.result, row.screenshot = string(res.Status), res.Screenshot
			if res.Note != "" && res.Status != apply.StatusDryRunOK {
				row.result += ": " + cut(res.Note, 50)
			}
		}
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if row.result == "" && errors.Is(err, apply.ErrClosed) {
				row.result = "skipped: closed posting"
			}
			if row.result == "" {
				row.result = "error: " + cut(err.Error(), 60)
			}
			fmt.Fprintf(out, "job %d: %v\n", row.id, err)
		}
		fmt.Fprintf(out, "job %d: done in %s\n", row.id, time.Since(started).Round(time.Second))
		rows = append(rows, row)
	}
	fmt.Fprintln(out)
	printRunRows(out, append(rows, skipped...))
	return printNoAdapter(ctx, e, rs, *only, out)
}

// hostJobs are the good jobs of one site no adapter takes.
type hostJobs struct {
	host string
	jobs []store.JobRecord
	// scores and the jobs are in the same order, best first.
	scores []int
}

// withoutAdapter lists every pending job with at least run.min_score that no
// adapter takes, by site, the sites with more jobs first. The company limit
// holds: a company already applied to is not listed again.
func withoutAdapter(ctx context.Context, e *env, rs runSettings, only string) ([]hostJobs, error) {
	list, err := e.store.List(ctx, store.ListFilter{MinScore: rs.MinScore})
	if err != nil {
		return nil, err
	}
	if rs.PerCompany > 0 {
		if list, _, err = onePerCompany(ctx, e, list, rs.PerCompany); err != nil {
			return nil, err
		}
	}
	var out []hostJobs
	at := map[string]int{}
	for _, r := range list {
		if !r.Passed || !runnable(r.Status) {
			continue
		}
		job, err := e.store.Job(ctx, r.ID)
		if err != nil {
			return nil, err
		}
		if only != "" && !hasSource(job.Sources, only) {
			continue
		}
		if _, ok := apply.For(job.ApplyURL); ok {
			continue
		}
		h := hostOf(job.ApplyURL)
		i, ok := at[h]
		if !ok {
			i = len(out)
			at[h] = i
			out = append(out, hostJobs{host: h})
		}
		out[i].jobs = append(out[i].jobs, job)
		out[i].scores = append(out[i].scores, r.Score)
	}
	sort.SliceStable(out, func(a, b int) bool { return len(out[a].jobs) > len(out[b].jobs) })
	return out, nil
}

// printNoAdapter prints the good jobs left for the owner to apply to by hand.
func printNoAdapter(ctx context.Context, e *env, rs runSettings, only string, out io.Writer) error {
	hosts, err := withoutAdapter(ctx, e, rs, only)
	if err != nil || len(hosts) == 0 {
		return err
	}
	n := 0
	for _, h := range hosts {
		n += len(h.jobs)
	}
	fmt.Fprintf(out, "\n%d good job(s) on %d site(s) without an adapter\n", n, len(hosts))
	tw := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "SITE\tID\tSCORE\tJOB\tLINK")
	for _, h := range hosts {
		for i, j := range h.jobs {
			fmt.Fprintf(tw, "%s\t%d\t%d\t%s\t%s\n", h.host, j.ID, h.scores[i], cut(j.Company+": "+j.Title, 60), j.ApplyURL)
		}
	}
	return tw.Flush()
}

// pickJobs returns the best jobs to apply to, one per company and title,
// and the ones a paused or capped platform or repeated failures hold back
// (for the summary).
func pickJobs(ctx context.Context, e *env, ap *applier, rs runSettings, only string) (picked, skipped []runRow, err error) {
	list, err := e.store.List(ctx, store.ListFilter{MinScore: rs.MinScore})
	if err != nil {
		return nil, nil, err
	}
	// Before the company limit: a job given up frees its company's place.
	if list, skipped, err = giveUp(ctx, e, list, rs.MaxFailures); err != nil {
		return nil, nil, err
	}
	if rs.PerCompany > 0 {
		var held map[int64]int64
		if list, held, err = onePerCompany(ctx, e, list, rs.PerCompany); err != nil {
			return nil, nil, err
		}
		if len(held) > 0 {
			fmt.Fprintf(ap.out, "%d job(s) held back, their company has another one:%s\n", len(held), heldList(held))
		}
	}
	seen := map[string]bool{}
	refused := map[string]bool{}
	for _, r := range list {
		if len(picked) >= rs.Top {
			break
		}
		if !r.Passed || !runnable(r.Status) {
			continue
		}
		job, err := e.store.Job(ctx, r.ID)
		if err != nil {
			return nil, nil, err
		}
		if only != "" && !hasSource(job.Sources, only) {
			continue
		}
		key := store.TitleKey(job.Company, job.Title)
		if seen[key] {
			continue
		}
		seen[key] = true
		ap.resolveShort(ctx, &job)
		ap.resolveEmployer(ctx, &job)
		row := runRow{id: r.ID, score: r.Score, job: cut(job.Company+": "+job.Title, 48), channel: jobChannel(job)}
		ad, err := adapterFor(job)
		if err != nil {
			continue // printNoAdapter lists them all
		}
		if refused[ad.Name()] {
			continue
		}
		if err := ap.guard.Allow(ctx, ad.Name()); err != nil {
			if errors.Is(err, guard.ErrPaused) || errors.Is(err, guard.ErrCapReached) {
				refused[ad.Name()] = true
				row.result = err.Error()
				skipped = append(skipped, row)
				continue
			}
			return nil, nil, err
		}
		picked = append(picked, row)
	}
	return picked, skipped, nil
}

// giveUp marks failed, with the reason, every job of list whose last limit
// live attempts failed the same way: it would fail again and take the place
// of another job in every run. It returns the list without them and one
// summary row for each. `jobpilot apply <id>` still tries such a job.
func giveUp(ctx context.Context, e *env, list []store.ListRow, limit int) (keep []store.ListRow, rows []runRow, err error) {
	if limit <= 0 {
		return list, nil, nil
	}
	streaks, err := e.store.FailureStreaks(ctx)
	if err != nil {
		return nil, nil, err
	}
	for _, r := range list {
		st := streaks[r.ID]
		if !r.Passed || !runnable(r.Status) || st.Count < limit {
			keep = append(keep, r)
			continue
		}
		note := fmt.Sprintf("gave up after %d attempts: %s", st.Count, st.Note)
		if err := e.store.SetStatus(ctx, r.ID, store.StatusFailed, note); err != nil {
			return nil, nil, err
		}
		rows = append(rows, runRow{id: r.ID, score: r.Score, job: cut(r.Company+": "+r.Title, 48), channel: "-", result: cut(note, 90)})
	}
	return keep, rows, nil
}

// runnable is a status the run applies to.
func runnable(s store.Status) bool {
	return s == "" || s == store.StatusNew || s == store.StatusTailored
}

// onePerCompany applies run.per_company: it leaves out every pending job of
// a company already applied to, and of each other company keeps the limit
// best (a Go title first, then the higher score). The jobs left out stay
// pending: each run decides again, so when the job a company kept is closed,
// rejected by the filter or given up, the next one takes its place.
func onePerCompany(ctx context.Context, e *env, list []store.ListRow, limit int) ([]store.ListRow, map[int64]int64, error) {
	taken := map[string]int64{}
	for _, st := range []store.Status{store.StatusApplied, store.StatusNeedsOwner, store.StatusNeedsInput} {
		done, err := e.store.List(ctx, store.ListFilter{MinScore: math.MinInt32, Status: st, All: true})
		if err != nil {
			return nil, nil, err
		}
		for _, r := range done {
			if st == store.StatusNeedsInput {
				// Only a questionnaire waits after the application was sent.
				_, note, err := e.store.Application(ctx, r.ID)
				if err != nil {
					return nil, nil, err
				}
				if !strings.HasPrefix(note, apply.QuestionnaireNote) {
					continue
				}
			}
			if k := store.EmployerKey(r.Company, r.Title); k != "" && taken[k] == 0 {
				taken[k] = r.ID
			}
		}
	}
	keep, drop := companyLimit(list, taken, limit)
	return keep, drop, nil
}

// heldList prints the jobs left out as " #12 (kept #7)", in id order.
func heldList(held map[int64]int64) string {
	ids := slices.Sorted(maps.Keys(held))
	var b strings.Builder
	for _, id := range ids {
		fmt.Fprintf(&b, " #%d (kept #%d)", id, held[id])
	}
	return b.String()
}

// pendingStatus is a job the run may still apply to (needs_input waits for
// an answer but holds its company's place).
func pendingStatus(s store.Status) bool {
	return runnable(s) || s == store.StatusNeedsInput
}

// goTitle finds Go named in a job title.
var goTitle = regexp.MustCompile(`(?i)(?:^|[^a-z0-9])(?:golang|go)(?:$|[^a-z0-9-])`)

// companyLimit is the rule of onePerCompany on a list in score order. taken
// maps an employer key to its job already applied to. drop maps each job
// left out to the job its company kept.
func companyLimit(list []store.ListRow, taken map[string]int64, limit int) (keep []store.ListRow, drop map[int64]int64) {
	drop = map[int64]int64{}
	byCompany := map[string][]int{} // pending rows per company, in score order
	for i, r := range list {
		if !r.Passed || !pendingStatus(r.Status) {
			continue
		}
		if k := store.EmployerKey(r.Company, r.Title); k != "" {
			byCompany[k] = append(byCompany[k], i)
		}
	}
	gone := map[int]bool{}
	for k, rows := range byCompany {
		if id, ok := taken[k]; ok {
			for _, i := range rows {
				if list[i].ID != id {
					drop[list[i].ID], gone[i] = id, true
				}
			}
			continue
		}
		if len(rows) <= limit {
			continue
		}
		// Go titles first; sort.SliceStable keeps the score order within.
		sort.SliceStable(rows, func(a, b int) bool {
			return goTitle.MatchString(list[rows[a]].Title) && !goTitle.MatchString(list[rows[b]].Title)
		})
		for _, i := range rows[limit:] {
			drop[list[i].ID], gone[i] = list[rows[0]].ID, true
		}
	}
	for i, r := range list {
		if !gone[i] {
			keep = append(keep, r)
		}
	}
	return keep, drop
}

// jobChannel says how the job is applied to: LinkedIn Easy Apply, an ATS
// adapter, or needs_adapter.
func jobChannel(job store.JobRecord) string {
	if p, ok := linkedin.RawPosting(job.Raw); ok && job.Source == linkedin.SourceName && p.EasyApply {
		return "easy_apply"
	}
	if ad, ok := apply.For(job.ApplyURL); ok {
		if job.Source == linkedin.SourceName {
			return "external/" + ad.Name()
		}
		return ad.Name()
	}
	return "needs_adapter"
}

func hasSource(srcs []string, s string) bool {
	for _, x := range srcs {
		if x == s {
			return true
		}
	}
	return false
}

func hostOf(raw string) string {
	h := hostKey(raw)
	if h == "" {
		return "no apply URL"
	}
	return h
}

// tailored reports whether out/<id> already holds a resume to send: a
// hand-made resume.pdf or an up-to-date tailored one.
func tailored(dir string, id int64) bool {
	if _, err := os.Stat(filepath.Join(dir, "out", itoa(id), "resume.pdf")); err == nil {
		return true
	}
	return tailoredFile(dir, id, ".pdf") != ""
}

// tailoredFile returns the resume `tailor` wrote for a job
// (First-Last-CV-company.pdf or .docx), or "" when there is none or it is
// older than profile.yaml: a fact edited or removed from the profile must
// not go out in an old resume.
func tailoredFile(dir string, id int64, ext string) string {
	prof, err := os.Stat(filepath.Join(dir, "profile.yaml"))
	if err != nil {
		return ""
	}
	found, _ := filepath.Glob(filepath.Join(dir, "out", itoa(id), "*-CV-*"+ext))
	for _, f := range found {
		if fi, err := os.Stat(f); err == nil && !fi.ModTime().Before(prof.ModTime()) {
			return f
		}
	}
	return ""
}

func runTailorOptions(e *env, noLLM bool) (resume.Options, string, error) {
	var opts resume.Options
	if noLLM {
		return opts, "", nil
	}
	cfg, err := llm.LoadConfig(settingsPath(e.dir))
	if err != nil {
		return opts, "", err
	}
	prov, model, err := newProvider(cfg)
	if err != nil {
		return opts, "", err
	}
	opts.LLM = prov
	return opts, model, nil
}

func printRunRows(out io.Writer, rows []runRow) {
	if len(rows) == 0 {
		return
	}
	tw := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "ID\tSCORE\tJOB\tCHANNEL\tRESULT\tSCREENSHOT")
	for _, r := range rows {
		fmt.Fprintf(tw, "%d\t%d\t%s\t%s\t%s\t%s\n", r.id, r.score, r.job, r.channel, r.result, shortPath(r.screenshot))
	}
	tw.Flush()
}

// shortPath keeps the out/<id>/file part of a screenshot path.
func shortPath(p string) string {
	if p == "" {
		return "-"
	}
	parts := strings.Split(filepath.ToSlash(p), "/")
	if len(parts) > 3 {
		parts = parts[len(parts)-3:]
	}
	return strings.Join(parts, "/")
}
