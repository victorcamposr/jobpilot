package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"text/tabwriter"
	"time"

	"github.com/go-rod/rod"
	"gopkg.in/yaml.v3"

	"github.com/victorcamposr/jobpilot/internal/browser"
	"github.com/victorcamposr/jobpilot/internal/linkedin"
	"github.com/victorcamposr/jobpilot/internal/match"
	"github.com/victorcamposr/jobpilot/internal/profile"
	"github.com/victorcamposr/jobpilot/internal/source"
	"github.com/victorcamposr/jobpilot/internal/store"
)

var profileHome = profile.Home

// env holds what most commands need.
type env struct {
	dir       string
	store     *store.Store
	matcher   *match.Matcher
	profile   *profile.Profile
	languages []match.Language // accepted, from settings.yaml
}

func openEnv(ctx context.Context) (*env, error) {
	dir, err := home()
	if err != nil {
		return nil, err
	}
	p, a, err := profile.Load(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("%w\ncopy examples/profile.yaml and examples/answers.yaml to %s and edit them", err, dir)
	}
	if err != nil {
		return nil, err
	}
	levels, err := match.LoadLevels(settingsPath(dir))
	if err != nil {
		return nil, err
	}
	langs, err := match.LoadLanguages(settingsPath(dir))
	if err != nil {
		return nil, err
	}
	english, err := match.LoadEnglish(settingsPath(dir))
	if err != nil {
		return nil, err
	}
	local, err := localCompanies(dir)
	if err != nil {
		return nil, err
	}
	st, err := store.Open(ctx, dbPath(dir))
	if err != nil {
		return nil, err
	}
	m := match.New(p, a)
	m.SetLevels(levels)
	m.SetLanguages(langs)
	m.SetEnglish(english)
	m.SetLocalCompanies(local)
	return &env{dir: dir, store: st, matcher: m, profile: p, languages: langs}, nil
}

// localCompanies returns a test of whether a company is Brazilian or Latin
// American: named in local_companies of settings.yaml, or with its board in
// companies.yaml.
func localCompanies(dir string) (func(string) bool, error) {
	names, err := match.LoadLocalCompanies(settingsPath(dir))
	if err != nil {
		return nil, err
	}
	boards, err := source.LoadCompanies(filepath.Join(dir, "companies.yaml"))
	if err != nil {
		return nil, err
	}
	keys := map[string]bool{}
	for _, n := range append(names, boards.Slugs()...) {
		if k := store.CompanyKey(n); k != "" {
			keys[k] = true
		}
	}
	return func(company string) bool { return keys[store.CompanyKey(company)] }, nil
}

// rescore evaluates the given jobs and stores the results.
func (e *env) rescore(ctx context.Context, jobs []store.JobRecord) (map[int64]match.Result, error) {
	results := make([]match.Result, len(jobs))
	next := make(chan int)
	var wg sync.WaitGroup
	for range max(1, runtime.NumCPU()/2) {
		wg.Go(func() {
			for i := range next {
				results[i] = e.matcher.Evaluate(jobs[i].Job)
			}
		})
	}
	for i := range jobs {
		next <- i
	}
	close(next)
	wg.Wait()

	out := make(map[int64]match.Result, len(jobs))
	scores := make([]store.Score, len(jobs))
	for i, r := range results {
		detail, err := json.Marshal(r)
		if err != nil {
			return nil, err
		}
		scores[i] = store.Score{JobID: jobs[i].ID, Passed: r.Passed, Reason: r.Reason, Score: r.Score, Detail: detail, Gaps: r.GapTerms()}
		out[jobs[i].ID] = r
	}
	return out, e.store.SaveScores(ctx, scores)
}

type fetchResult struct {
	src   source.Source
	jobs  []source.Job
	err   error
	start time.Time
	took  time.Duration
}

func cmdFetch(ctx context.Context, args []string, out io.Writer) error {
	fs := newFlags("fetch")
	only := fs.String("source", "", "fetch only this source")
	noBrowser := fs.Bool("no-browser", false, "skip the sources that need the browser (linkedin)")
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
	_, err = fetchJobs(ctx, e, fetchOptions{Only: *only, NoBrowser: *noBrowser, Mode: mode}, out)
	return err
}

// fetchOptions selects the sources of a fetch.
type fetchOptions struct {
	Only      string // one source, "" for all
	NoBrowser bool   // skip browser sources
	Mode      browser.Mode
	// Page opens a page on a browser the caller already runs; nil launches
	// one for the browser sources.
	Page func(ctx context.Context) (*rod.Page, func(), error)
}

// fetchSummary is what a fetch stored.
type fetchSummary struct {
	IDs    map[string][]int64 // job ids per source
	Scores map[int64]match.Result
}

// fetchJobs runs the sources, stores and scores the jobs and prints the
// table.
func fetchJobs(ctx context.Context, e *env, o fetchOptions, out io.Writer) (fetchSummary, error) {
	sum := fetchSummary{IDs: map[string][]int64{}}
	companies, err := source.LoadCompanies(filepath.Join(e.dir, "companies.yaml"))
	if err != nil {
		return sum, err
	}
	cfg := source.Config{
		Client:      source.NewClient(),
		Companies:   companies,
		GitHubToken: os.Getenv("GITHUB_TOKEN"),
		Calls:       e.store,
		GupyTerms:   gupyTerms(settingsPath(e.dir)),
		Languages:   languageNames(e.languages),
	}
	off, err := sourcesOff(settingsPath(e.dir))
	if err != nil {
		return sum, err
	}
	if o.Only == "" { // a source asked for by name runs even when it is off
		cfg.Off = off
	}
	all := source.All(cfg)
	li, liNote, err := newLinkedInSource(ctx, e, o, out)
	if err != nil {
		return sum, err
	}
	if li != nil {
		all = append(all, li)
	}
	var srcs []source.Source
	names := []string{}
	for _, s := range all {
		names = append(names, s.Name())
		if o.Only == "" || s.Name() == o.Only {
			srcs = append(srcs, s)
		}
	}
	if o.Only == linkedin.SourceName && li == nil {
		return sum, fmt.Errorf("linkedin: %s", liNote)
	}
	if len(srcs) == 0 {
		return sum, fmt.Errorf("unknown source %q; sources: %s", o.Only, strings.Join(append(names, linkedin.SourceName), ", "))
	}
	if liNote != "" {
		fmt.Fprintf(out, "linkedin skipped: %s\n", liNote)
	}

	// Sources talk to different hosts, so they run in parallel; the client
	// spaces calls to the same host.
	results := make([]fetchResult, len(srcs))
	var wg sync.WaitGroup
	for i, s := range srcs {
		wg.Go(func() {
			start := time.Now()
			jobs, err := s.Fetch(ctx)
			results[i] = fetchResult{src: s, jobs: jobs, err: err, start: start, took: time.Since(start)}
		})
	}
	wg.Wait()

	created := map[string]int{}
	for _, r := range results {
		name := r.src.Name()
		status := "ok"
		switch {
		case errors.Is(r.err, source.ErrQuota):
			status = "skipped"
		case r.err != nil && len(r.jobs) > 0:
			status = "partial"
		case r.err != nil:
			status = "error"
		}
		errText := ""
		if r.err != nil {
			errText = r.err.Error()
		}
		if err := e.store.RecordCall(context.WithoutCancel(ctx), name, r.start, status, len(r.jobs), errText); err != nil {
			return sum, err
		}
		for _, j := range r.jobs {
			id, isNew, err := e.store.UpsertJob(context.WithoutCancel(ctx), j)
			if err != nil {
				fmt.Fprintf(os.Stderr, "%s: skip job %s: %v\n", name, j.ExternalID, err)
				continue
			}
			sum.IDs[name] = append(sum.IDs[name], id)
			if isNew {
				created[name]++
			}
		}
		var ce *linkedin.ChallengeError
		if errors.As(r.err, &ce) {
			if until, err := pauseLinkedIn(context.WithoutCancel(ctx), e, ce.Challenge); err == nil {
				fmt.Fprintf(out, "linkedin asked for a human (%s: %s): paused until %s\n", ce.Challenge.Kind, ce.Challenge.Reason, until.Format("2006-01-02 15:04"))
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return sum, err
	}

	jobs, err := e.store.Jobs(ctx)
	if err != nil {
		return sum, err
	}
	scores, err := e.rescore(ctx, jobs)
	if err != nil {
		return sum, err
	}
	sum.Scores = scores

	tw := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "SOURCE\tFETCHED\tNEW\tPASSED\tTIME\tSTATUS")
	var tf, tn, tp int
	for _, r := range results {
		name := r.src.Name()
		passed := 0
		seen := map[int64]bool{}
		for _, id := range sum.IDs[name] {
			if !seen[id] && scores[id].Passed {
				passed++
			}
			seen[id] = true
		}
		status := "ok"
		if r.err != nil {
			status = firstLine(r.err.Error(), 90)
		}
		fmt.Fprintf(tw, "%s\t%d\t%d\t%d\t%s\t%s\n", name, len(r.jobs), created[name], passed, r.took.Round(100*time.Millisecond), status)
		tf, tn, tp = tf+len(r.jobs), tn+created[name], tp+passed
	}
	fmt.Fprintf(tw, "total\t%d\t%d\t%d\t\t\n", tf, tn, tp)
	if err := tw.Flush(); err != nil {
		return sum, err
	}
	for _, r := range results {
		if s, ok := r.src.(*linkedin.Search); ok {
			rs, err := loadRunSettings(settingsPath(e.dir))
			if err != nil {
				return sum, err
			}
			yields, err := e.store.QueryYields(ctx, linkedin.SourceName, rs.MinScore)
			if err != nil {
				return sum, err
			}
			printLinkedInStats(out, s, r.jobs, sum.IDs[linkedin.SourceName], scores, yields, r.took)
		}
	}
	total := 0
	for _, r := range scores {
		if r.Passed {
			total++
		}
	}
	fmt.Fprintf(out, "\n%d jobs stored, %d pass the filter. Next: jobpilot list\n", len(jobs), total)
	return sum, nil
}

func cmdRescore(ctx context.Context, args []string, out io.Writer) error {
	if err := newFlags("rescore").Parse(args); err != nil {
		return err
	}
	e, err := openEnv(ctx)
	if err != nil {
		return err
	}
	defer e.store.Close()
	jobs, err := e.store.Jobs(ctx)
	if err != nil {
		return err
	}
	scores, err := e.rescore(ctx, jobs)
	if err != nil {
		return err
	}
	n := 0
	for _, r := range scores {
		if r.Passed {
			n++
		}
	}
	fmt.Fprintf(out, "%d jobs scored, %d pass the filter\n", len(jobs), n)
	return nil
}

func cmdList(ctx context.Context, args []string, out io.Writer) error {
	fs := newFlags("list")
	minScore := fs.Int("min-score", 0, "hide jobs scoring below N")
	status := fs.String("status", "", "only this application status (new, skipped, tailored, needs_input, applied, failed, paused)")
	all := fs.Bool("all", false, "include jobs that failed the filter, with the reason")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *status != "" && !store.Status(*status).Valid() {
		return fmt.Errorf("unknown status %q", *status)
	}
	e, err := openEnv(ctx)
	if err != nil {
		return err
	}
	defer e.store.Close()
	rows, err := e.store.List(ctx, store.ListFilter{MinScore: *minScore, Status: store.Status(*status), All: *all})
	if err != nil {
		return err
	}
	if len(rows) == 0 {
		fmt.Fprintln(out, "no jobs; run jobpilot fetch first, or try --all")
		return nil
	}
	tw := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	header := "ID\tSCORE\tSTATUS\tCOMPANY\tTITLE\tSOURCE\tPOSTED"
	if *all {
		header += "\tREASON"
	}
	fmt.Fprintln(tw, header)
	for _, r := range rows {
		posted := ""
		if !r.PostedAt.IsZero() {
			posted = r.PostedAt.Format("2006-01-02")
		}
		line := fmt.Sprintf("%d\t%d\t%s\t%s\t%s\t%s\t%s", r.ID, r.Score, r.Status, cut(r.Company, 24), cut(r.Title, 60), r.Source, posted)
		if *all {
			line += "\t" + r.Reason
		}
		fmt.Fprintln(tw, line)
	}
	if err := tw.Flush(); err != nil {
		return err
	}
	fmt.Fprintf(out, "\n%d jobs\n", len(rows))
	return nil
}

func cmdShow(ctx context.Context, args []string, out io.Writer) error {
	fs := newFlags("show")
	full := fs.Bool("full", false, "print the whole description")
	// Accept the id before or after the flags.
	var idArg string
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		idArg, args = args[0], args[1:]
	}
	if err := fs.Parse(args); err != nil {
		return err
	}
	if idArg == "" && fs.NArg() > 0 {
		idArg = fs.Arg(0)
	}
	id, err := strconv.ParseInt(idArg, 10, 64)
	if err != nil {
		return fmt.Errorf("show needs a job id: %w", errUsage)
	}
	e, err := openEnv(ctx)
	if err != nil {
		return err
	}
	defer e.store.Close()
	j, err := e.store.Job(ctx, id)
	if err != nil {
		return err
	}
	// Score with the current profile, so an edited profile shows at once.
	r := e.matcher.Evaluate(j.Job)

	fmt.Fprintf(out, "#%d %s\n%s\n\n", j.ID, j.Title, j.Company)
	kv := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	row := func(k, v string) {
		if v != "" {
			fmt.Fprintf(kv, "%s\t%s\n", k, v)
		}
	}
	row("Location", j.Location)
	row("Remote", strconv.FormatBool(j.Remote))
	row("Region hints", strings.Join(j.Countries, ", "))
	row("Sources", strings.Join(j.Sources, ", "))
	row("Apply", j.ApplyURL)
	if !j.PostedAt.IsZero() {
		row("Posted", j.PostedAt.Format("2006-01-02"))
	}
	row("Salary", j.Salary)
	row("Contract", j.Contract)
	row("Tags", strings.Join(j.Tags, ", "))
	verdict := "passes the filter"
	if !r.Passed {
		verdict = "rejected: " + r.Reason
	}
	row("Verdict", verdict)
	if r.Language != "" {
		row("Language", r.Language.Label())
	}
	row("Go", r.GoEvidence)
	row("Node.js", r.NodeEvidence)
	row("Notes", strings.Join(r.Notes, "; "))
	row("Score", strconv.Itoa(r.Score)+"/100")
	if err := kv.Flush(); err != nil {
		return err
	}

	if len(r.Hits) > 0 {
		fmt.Fprintln(out, "\nScore breakdown")
		tw := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
		fmt.Fprintln(tw, "  TERM\tSECTION\tWEIGHT\tYOU\tCREDIT")
		for _, h := range r.Hits {
			you := string(h.Evidence)
			if you == "" {
				you = "-"
			}
			fmt.Fprintf(tw, "  %s\t%s\t%.2f\t%s\t%.2f\n", h.Term, h.Section, h.Weight, you, h.Credit)
		}
		if err := tw.Flush(); err != nil {
			return err
		}
	}
	if len(r.Gaps) > 0 {
		var g []string
		for _, x := range r.Gaps {
			g = append(g, x.Term+" ("+x.Section+")")
		}
		fmt.Fprintf(out, "\nGaps: %s\n", strings.Join(g, ", "))
	}
	desc := j.Description
	if !*full {
		if rs := []rune(desc); len(rs) > 1500 {
			desc = string(rs[:1500]) + "\n[...] (--full for the rest)"
		}
	}
	fmt.Fprintf(out, "\nDescription\n%s\n", desc)
	return nil
}

func cmdGaps(ctx context.Context, args []string, out io.Writer) error {
	fs := newFlags("gaps")
	top := fs.Int("top", 30, "show the N most frequent gaps")
	if err := fs.Parse(args); err != nil {
		return err
	}
	e, err := openEnv(ctx)
	if err != nil {
		return err
	}
	defer e.store.Close()
	gaps, jobs, err := e.store.GapCounts(ctx)
	if err != nil {
		return err
	}
	if jobs == 0 {
		fmt.Fprintln(out, "no matched jobs yet; run jobpilot fetch first")
		return nil
	}
	sort.SliceStable(gaps, func(i, k int) bool { return gaps[i].Jobs > gaps[k].Jobs })
	if *top > 0 && len(gaps) > *top {
		gaps = gaps[:*top]
	}
	fmt.Fprintf(out, "Skills asked by the %d matched jobs that your profile lacks:\n\n", jobs)
	tw := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "SKILL\tJOBS\tSHARE")
	for _, g := range gaps {
		fmt.Fprintf(tw, "%s\t%d\t%d%%\n", g.Term, g.Jobs, (100*g.Jobs+jobs/2)/jobs)
	}
	return tw.Flush()
}

func cut(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}

func firstLine(s string, n int) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i] + " (+more)"
	}
	return cut(s, n)
}

// languageNames turns the accepted languages into the names source.Config
// takes.
func languageNames(langs []match.Language) []string {
	out := make([]string, len(langs))
	for i, l := range langs {
		out[i] = string(l)
	}
	return out
}

// sourcesOff reads sources_off from settings.yaml: the sources fetch and run
// leave out. LinkedIn has its own switch, linkedin.enabled.
func sourcesOff(path string) ([]string, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var s struct {
		Off []string `yaml:"sources_off"`
	}
	if err := yaml.Unmarshal(data, &s); err != nil {
		return nil, fmt.Errorf("settings.yaml: %w", err)
	}
	var names []string
	for _, src := range source.All(source.Config{}) {
		names = append(names, src.Name())
	}
	for _, n := range s.Off {
		if !slices.Contains(names, n) {
			return nil, fmt.Errorf("settings.yaml sources_off: unknown source %q; sources: %s", n, strings.Join(names, ", "))
		}
	}
	return s.Off, nil
}

// gupyTerms reads gupy.terms from settings.yaml (nil: the defaults).
func gupyTerms(path string) []string {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var s struct {
		Gupy struct {
			Terms []string `yaml:"terms"`
		} `yaml:"gupy"`
	}
	if yaml.Unmarshal(data, &s) != nil {
		return nil
	}
	return s.Gupy.Terms
}
