package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/victorcamposr/jobpilot/internal/apply"
	"github.com/victorcamposr/jobpilot/internal/guard"
	"github.com/victorcamposr/jobpilot/internal/linkedin"
	"github.com/victorcamposr/jobpilot/internal/source"
	"github.com/victorcamposr/jobpilot/internal/store"
)

func TestLoadRunSettings(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.yaml")
	s, err := loadRunSettings(path)
	if err != nil || s.MinScore != 45 || s.Top != 3 {
		t.Fatalf("defaults: %+v %v", s, err)
	}
	if err := os.WriteFile(path, []byte("levels: [mid]\nrun:\n  min_score: 70\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if s, err = loadRunSettings(path); err != nil || s.MinScore != 70 || s.Top != 3 || s.PerCompany != 1 || s.TailorWorkers != 3 {
		t.Fatalf("override: %+v %v", s, err)
	}
	if err := os.WriteFile(path, []byte("run:\n  min_score: 120\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadRunSettings(path); err == nil {
		t.Fatal("min_score 120 accepted")
	}
}

func TestJobChannel(t *testing.T) {
	ea := linkedin.Posting{ID: "4497673110", URL: linkedin.ViewURL("4497673110"), Title: "Go", Company: "Acme", EasyApply: true}
	ext := linkedin.Posting{ID: "4462489072", URL: linkedin.ViewURL("4462489072"), Title: "Go", Company: "Acme",
		ExternalURL: "https://jobs.ashbyhq.com/acme/7365e947-c71f-4509-8392-9fa2cee37749"}
	other := ext
	other.ExternalURL = "https://careers.example.com/jobs/123"
	jobbol := ext
	jobbol.ExternalURL = "https://www.jobbol.com.br/vaga/123-go?cidade=1"
	cases := []struct {
		job  source.Job
		want string
	}{
		{ea.Job(), "easy_apply"},
		{ext.Job(), "external/ashby"},
		{other.Job(), "needs_adapter"},
		{jobbol.Job(), "external/jobbol"},
		{source.Job{Source: "greenhouse", ApplyURL: "https://job-boards.greenhouse.io/acme/jobs/1"}, "greenhouse"},
	}
	for _, c := range cases {
		if got := jobChannel(store.JobRecord{Job: c.job}); got != c.want {
			t.Errorf("%s: channel %q, want %q", c.job.ApplyURL, got, c.want)
		}
	}
	if got := shortPath(filepath.Join("home", "out", "12", "apply-linkedin-step2.png")); got != "out/12/apply-linkedin-step2.png" {
		t.Errorf("shortPath = %s", got)
	}
}

func TestExampleSettingsLoad(t *testing.T) {
	path := filepath.Join("..", "..", "examples", "settings.yaml")
	if s, err := loadRunSettings(path); err != nil || s.MinScore != 45 || s.Top != 3 {
		t.Fatalf("run: %+v %v", s, err)
	}
	if s, err := linkedin.LoadSettings(path); err != nil || len(s.Queries) != 5 || len(s.ExtraLocations) != 1 || s.GeoID != "106057199" || s.PageDelayS.Max != 8 {
		t.Fatalf("linkedin: %+v %v", s, err)
	}
	if _, err := guard.LoadSettings(path); err != nil {
		t.Fatalf("guard: %v", err)
	}
}

func TestCompanyLimit(t *testing.T) {
	row := func(id int64, score int, company, title string, st store.Status) store.ListRow {
		return store.ListRow{ID: id, Score: score, Passed: true, Company: company, Title: title, Status: st}
	}
	// Score order, as store.List returns it.
	list := []store.ListRow{
		row(1, 90, "PO&K", "Senior Java Developer", store.StatusNew),
		row(2, 85, "Acme", "Backend Engineer", store.StatusNew),
		row(3, 80, "Poandk", "Golang Developer", store.StatusTailored),
		row(4, 75, "Acme", "Platform Engineer", ""),
		row(5, 70, "Done Inc", "Go Engineer", store.StatusNew),
		row(6, 65, "Jobgether", "Go Developer", store.StatusNew),
		row(7, 60, "Jobgether", "Backend Developer (Go)", store.StatusNew),
		row(11, 58, "Jobgether", "Go Developer (Remote)", store.StatusNew),
		row(8, 55, "PO&K", "Go-to-market Engineer", store.StatusNew),
		row(9, 50, "Solo", "Engineer", store.StatusNew),
		row(10, 50, "Acme", "Old one", store.StatusSkipped),
	}
	keep, drop := companyLimit(list, map[string]int64{store.CompanyKey("Done"): 99}, 1)
	want := map[int64]int64{
		1: 3, 8: 3, // PO&K keeps its Go job over the higher score
		4:  2,  // no Go title: the higher score stays
		5:  99, // the company was applied to already
		11: 6,  // a job board: only the same title is the same job
	}
	if len(drop) != len(want) {
		t.Fatalf("drop = %v, want %v", drop, want)
	}
	for id, kept := range want {
		if drop[id] != kept {
			t.Errorf("job %d: kept #%d, want #%d", id, drop[id], kept)
		}
	}
	var ids []int64
	for _, r := range keep {
		ids = append(ids, r.ID)
	}
	if fmt.Sprint(ids) != "[2 3 6 7 9 10]" {
		t.Errorf("keep = %v", ids)
	}
	if keep, drop = companyLimit(list, nil, 2); len(drop) != 1 || drop[8] != 3 || len(keep) != 10 {
		t.Errorf("limit 2: drop = %v", drop)
	}
}

func TestGiveUp(t *testing.T) {
	setup(t)
	runOut(t, "rescore")
	ctx := context.Background()
	st, err := store.Open(ctx, dbPath(os.Getenv("JOBPILOT_HOME")))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	e := &env{store: st}
	attempt := func(live bool, status, note string) {
		t.Helper()
		d, _ := json.Marshal(map[string]string{"note": note})
		if _, err := st.RecordApplyRun(ctx, store.ApplyRun{JobID: 1, Platform: "gupy", Live: live, Status: status, Detail: d}); err != nil {
			t.Fatal(err)
		}
	}
	check := func(when string, wantKept int, want store.Status) {
		t.Helper()
		list, err := st.List(ctx, store.ListFilter{})
		if err != nil {
			t.Fatal(err)
		}
		keep, rows, err := giveUp(ctx, e, list, 3)
		if err != nil || len(keep) != wantKept || len(rows) != len(list)-wantKept {
			t.Fatalf("%s: keep %d rows %d of %d, %v", when, len(keep), len(rows), len(list), err)
		}
		if got, note, _ := st.Application(ctx, 1); got != want {
			t.Fatalf("%s: status %s (%s), want %s", when, got, note, want)
		}
	}
	attempt(true, "failed", "no button")
	attempt(true, "failed", "no button")
	check("two failures", 1, store.StatusNew)
	attempt(true, "failed", "form not shown after 15s")
	check("another failure starts over", 1, store.StatusNew)
	attempt(true, "failed", "form not shown after 20s")
	attempt(false, "dry_run_ok", "")
	attempt(false, "failed", "form not shown after 15s")
	check("dry runs do not count", 1, store.StatusNew)
	attempt(true, "failed", "form not shown after 31s")
	check("three alike", 0, store.StatusFailed)
	if _, note, _ := st.Application(ctx, 1); note != "gave up after 3 attempts: form not shown after 31s" {
		t.Errorf("note = %q", note)
	}
	runOut(t, "rescore")
	if got, _, _ := st.Application(ctx, 1); got != store.StatusFailed {
		t.Errorf("a new score brought it back: %s", got)
	}
}

// The place of a company goes to its next job when the kept one is no
// longer pending, and never comes back once an application was sent.
func TestCompanyPlaceIsFreed(t *testing.T) {
	setup(t)
	ctx := context.Background()
	st, err := store.Open(ctx, dbPath(os.Getenv("JOBPILOT_HOME")))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	e := &env{store: st}
	var ids []int64
	for i, title := range []string{"Go Developer", "Backend Developer", "API Developer"} {
		n := fmt.Sprint(10 + i)
		id, _, err := st.UpsertJob(ctx, source.Job{Source: "remoteok", ExternalID: n, Company: "Hooli", Title: title, ApplyURL: "https://example.com/" + n})
		if err != nil {
			t.Fatal(err)
		}
		if err := st.SaveScore(ctx, store.Score{JobID: id, Passed: true, Score: 90 - i}); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	check := func(when string, want ...int64) {
		t.Helper()
		list, err := st.List(ctx, store.ListFilter{})
		if err != nil {
			t.Fatal(err)
		}
		keep, _, err := onePerCompany(ctx, e, list, 1)
		if err != nil {
			t.Fatal(err)
		}
		var got []int64
		for _, r := range keep {
			if runnable(r.Status) {
				got = append(got, r.ID)
			}
		}
		if fmt.Sprint(got) != fmt.Sprint(want) {
			t.Errorf("%s: keep %v, want %v", when, got, want)
		}
	}
	check("fresh", ids[0])
	if err := st.SaveScore(ctx, store.Score{JobID: ids[0], Passed: false, Reason: "level: lead"}); err != nil {
		t.Fatal(err)
	}
	check("the kept job fails the filter", ids[1])
	if err := st.SetStatus(ctx, ids[1], store.StatusNeedsInput, "required questions without an answer: Years?"); err != nil {
		t.Fatal(err)
	}
	check("the kept job waits for an answer")
	if err := st.SetStatus(ctx, ids[1], store.StatusSkipped, store.NotAFitPrefix+"closed posting"); err != nil {
		t.Fatal(err)
	}
	check("the kept job closed", ids[2])
	if err := st.SetStatus(ctx, ids[1], store.StatusNeedsInput, apply.QuestionnaireNote+"required questions without an answer: Years?"); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveScore(ctx, store.Score{JobID: ids[1], Passed: false, Reason: "level: lead"}); err != nil {
		t.Fatal(err)
	}
	check("the company has an application with a questionnaire")
}

func TestSourcesOff(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.yaml")
	if off, err := sourcesOff(path); err != nil || off != nil {
		t.Fatalf("no file: %v %v", off, err)
	}
	write := func(body string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("sources_off: [ashby, remotive]\n")
	if off, err := sourcesOff(path); err != nil || len(off) != 2 {
		t.Fatalf("two sources: %v %v", off, err)
	}
	write("sources_off: [ashbi]\n")
	if _, err := sourcesOff(path); err == nil || !strings.Contains(err.Error(), `"ashbi"`) {
		t.Fatalf("a misspelled source must be refused: %v", err)
	}
}
