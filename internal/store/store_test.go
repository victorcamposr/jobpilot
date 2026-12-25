package store

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/victorcamposr/jobpilot/internal/source"
)

func open(t *testing.T) *Store {
	t.Helper()
	s, err := Open(context.Background(), filepath.Join(t.TempDir(), "jobpilot.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func job(src, id, company, title, url string) source.Job {
	return source.Job{
		Source: src, ExternalID: id, Company: company, Title: title, ApplyURL: url,
		Remote: true, Countries: []string{"Brazil"}, Description: "Go and PostgreSQL",
		PostedAt: time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC), Raw: json.RawMessage(`{"a":1}`),
	}
}

func count(t *testing.T, s *Store, table string) int {
	t.Helper()
	var n int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM ` + table).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestUpsertIsIdempotent(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	j := job("greenhouse", "acme:1", "Acme", "Backend Engineer (Go)", "https://boards.greenhouse.io/acme/jobs/1?utm_source=x")
	id, created, err := s.UpsertJob(ctx, j)
	if err != nil || !created {
		t.Fatalf("first upsert: %d %v %v", id, created, err)
	}
	id2, created, err := s.UpsertJob(ctx, j)
	if err != nil || created || id2 != id {
		t.Fatalf("second upsert: %d %v %v", id2, created, err)
	}
	if n := count(t, s, "jobs"); n != 1 {
		t.Fatalf("%d jobs", n)
	}
	got, err := s.Job(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if got.Title != j.Title || !got.Remote || got.Countries[0] != "Brazil" || !got.PostedAt.Equal(j.PostedAt) || string(got.Raw) != `{"a":1}` {
		t.Fatalf("round trip: %+v", got)
	}
	if len(got.Sources) != 1 || got.Sources[0] != "greenhouse" {
		t.Fatalf("sources %v", got.Sources)
	}
}

func TestDedupe(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	a, _, err := s.UpsertJob(ctx, job("lever", "acme:x", "Acme", "Senior Go Engineer", "https://jobs.lever.co/acme/x"))
	if err != nil {
		t.Fatal(err)
	}

	// Same posting, URL with tracking params, "/apply" and "www.": same row.
	b, created, err := s.UpsertJob(ctx, job("remotive", "99", "Acme", "Senior Go Engineer", "https://www.jobs.lever.co/acme/x/apply?lever-source=remotive#top"))
	if err != nil || created || b != a {
		t.Fatalf("same canonical url: id %d created %v err %v", b, created, err)
	}

	// Another board with its own URL but the same company and title: merged.
	c, created, err := s.UpsertJob(ctx, job("weworkremotely", "w1", "ACME Inc.", "Senior Go Engineer (Remote)", "https://weworkremotely.com/remote-jobs/acme-1"))
	if err != nil || created || c != a {
		t.Fatalf("cross-board title merge: id %d created %v err %v", c, created, err)
	}

	// The same board posting the same title twice: two openings, two rows.
	d, created, err := s.UpsertJob(ctx, job("lever", "acme:y", "Acme", "Senior Go Engineer", "https://jobs.lever.co/acme/y"))
	if err != nil || !created || d == a {
		t.Fatalf("second opening on one board: id %d created %v err %v", d, created, err)
	}

	got, _ := s.Job(ctx, a)
	if len(got.Sources) != 3 {
		t.Fatalf("job %d sources %v", a, got.Sources)
	}
	if got.Source != "lever" || got.Title != "Senior Go Engineer" {
		t.Fatalf("the first source owns the fields: %+v", got.Job)
	}
	if n := count(t, s, "jobs"); n != 2 {
		t.Fatalf("%d jobs, want 2", n)
	}
}

func TestCanonicalURL(t *testing.T) {
	cases := []struct{ in, want string }{
		{"https://jobs.lever.co/acme/123/apply", "https://jobs.lever.co/acme/123"},
		{"http://WWW.Example.com/jobs/1/?utm_source=a&utm_medium=b#x", "https://example.com/jobs/1"},
		{"https://acme.com/careers?gh_jid=42&gh_src=abc", "https://acme.com/careers?gh_jid=42"},
		{"https://acme.com/careers?b=2&a=1", "https://acme.com/careers?a=1&b=2"},
	}
	for _, tc := range cases {
		if got := CanonicalURL(tc.in); got != tc.want {
			t.Errorf("CanonicalURL(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestTitleKey(t *testing.T) {
	same := [][2][2]string{
		{{"Acme", "Backend Engineer"}, {"ACME Inc.", "Backend Engineer - Remote"}},
		{{"Café Ltda", "Engenheiro de Software Sênior"}, {"Cafe", "Engenheiro de software senior"}},
	}
	for _, p := range same {
		if TitleKey(p[0][0], p[0][1]) != TitleKey(p[1][0], p[1][1]) {
			t.Errorf("%v and %v should share a key", p[0], p[1])
		}
	}
	if TitleKey("Acme", "Backend Engineer") == TitleKey("Acme", "Frontend Engineer") {
		t.Error("different titles share a key")
	}
}

func TestScoresAndStatus(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	id, _, err := s.UpsertJob(ctx, job("ashby", "a:1", "Acme", "Go Developer", "https://jobs.ashbyhq.com/acme/1"))
	if err != nil {
		t.Fatal(err)
	}
	other, _, _ := s.UpsertJob(ctx, job("ashby", "a:2", "Acme", "Designer", "https://jobs.ashbyhq.com/acme/2"))

	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(s.SaveScore(ctx, Score{JobID: id, Passed: true, Score: 80, Gaps: []string{"Kafka", "AWS"}, Detail: json.RawMessage(`{"x":1}`)}))
	must(s.SaveScore(ctx, Score{JobID: other, Passed: false, Reason: "no Go"}))

	rows, err := s.List(ctx, ListFilter{})
	if err != nil || len(rows) != 1 || rows[0].ID != id || rows[0].Status != StatusNew || rows[0].Score != 80 {
		t.Fatalf("list: %+v %v", rows, err)
	}
	if rows, _ := s.List(ctx, ListFilter{All: true}); len(rows) != 2 {
		t.Fatalf("list all: %+v", rows)
	}
	if rows, _ := s.List(ctx, ListFilter{MinScore: 90}); len(rows) != 0 {
		t.Fatalf("min score: %+v", rows)
	}
	if rows, _ := s.List(ctx, ListFilter{All: true, Status: StatusSkipped}); len(rows) != 1 || rows[0].ID != other {
		t.Fatalf("status filter: %+v", rows)
	}

	// A later step moved the job on: rescoring must not reset it.
	must(s.SetStatus(ctx, id, StatusApplied, "sent"))
	must(s.SaveScore(ctx, Score{JobID: id, Passed: false, Reason: "changed"}))
	if rows, _ := s.List(ctx, ListFilter{All: true, Status: StatusApplied}); len(rows) != 1 {
		t.Fatalf("applied status lost: %+v", rows)
	}
	// A skipped job that now passes comes back as new.
	must(s.SaveScore(ctx, Score{JobID: other, Passed: true, Score: 10}))
	if rows, _ := s.List(ctx, ListFilter{Status: StatusNew}); len(rows) != 1 || rows[0].ID != other {
		t.Fatalf("skipped -> new: %+v", rows)
	}
	// A job skipped by hand stays skipped whatever the new score says.
	must(s.SetStatus(ctx, other, StatusSkipped, NotAFitPrefix+"wrong stack"))
	must(s.SaveScore(ctx, Score{JobID: other, Passed: true, Score: 10}))
	if rows, _ := s.List(ctx, ListFilter{All: true, Status: StatusSkipped}); len(rows) != 1 || rows[0].ID != other {
		t.Fatalf("hand skip lost on rescore: %+v", rows)
	}

	sc, err := s.GetScore(ctx, other)
	if err != nil || !sc.Passed || sc.Score != 10 {
		t.Fatalf("get score: %+v %v", sc, err)
	}
	must(s.SetStatus(ctx, id, StatusNeedsOwner, "email code: outlook not logged in"))
	if rows, _ := s.List(ctx, ListFilter{All: true, Status: StatusNeedsOwner}); len(rows) != 1 || rows[0].ID != id {
		t.Fatalf("needs_owner: %+v", rows)
	}
	if err := s.SetStatus(ctx, id, "bogus", ""); err == nil {
		t.Fatal("unknown status accepted")
	}
	if _, err := s.Job(ctx, 999); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing job: %v", err)
	}
}

func TestGapCounts(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	for i, gaps := range [][]string{{"Kafka", "AWS"}, {"Kafka"}, {"Terraform"}} {
		id, _, err := s.UpsertJob(ctx, job("remotive", string(rune('a'+i)), "Co", "Go Dev "+string(rune('a'+i)), "https://remotive.com/"+string(rune('a'+i))))
		if err != nil {
			t.Fatal(err)
		}
		if err := s.SaveScore(ctx, Score{JobID: id, Passed: i < 2, Gaps: gaps}); err != nil {
			t.Fatal(err)
		}
	}
	got, jobs, err := s.GapCounts(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if jobs != 2 || len(got) != 2 || got[0] != (GapCount{"Kafka", 2}) || got[1] != (GapCount{"AWS", 1}) {
		t.Fatalf("gaps %+v over %d jobs (failed jobs must not count)", got, jobs)
	}
}

func TestCallLog(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	now := time.Now()
	for _, c := range []struct {
		at     time.Time
		status string
	}{
		{now.Add(-30 * time.Hour), "ok"},
		{now.Add(-2 * time.Hour), "ok"},
		{now.Add(-1 * time.Hour), "error"},
		{now.Add(-1 * time.Minute), "skipped"},
	} {
		if err := s.RecordCall(ctx, "remotive", c.at, c.status, 0, ""); err != nil {
			t.Fatal(err)
		}
	}
	_ = s.RecordCall(ctx, "remoteok", now, "ok", 3, "")
	n, err := s.CallsSince(ctx, "remotive", now.Add(-24*time.Hour))
	if err != nil || n != 2 {
		t.Fatalf("calls in 24h: %d %v, want 2 (old and skipped ones excluded)", n, err)
	}
}

func TestReopenKeepsData(t *testing.T) {
	path := filepath.Join(t.TempDir(), "x.db")
	ctx := context.Background()
	s, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.UpsertJob(ctx, job("lever", "1", "A", "B", "https://a/b")); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s, err = Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if n := count(t, s, "jobs"); n != 1 {
		t.Fatalf("%d jobs after reopen", n)
	}
}

func TestKnownSourceJob(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	if ok, err := s.KnownSourceJob(ctx, "linkedin", "4497673110"); err != nil || ok {
		t.Fatalf("unknown job: %v %v", ok, err)
	}
	if _, _, err := s.UpsertJob(ctx, job("linkedin", "4497673110", "Acme", "Go Developer", "https://www.linkedin.com/jobs/view/4497673110/")); err != nil {
		t.Fatal(err)
	}
	if ok, err := s.KnownSourceJob(ctx, "linkedin", "4497673110"); err != nil || !ok {
		t.Fatalf("known job: %v %v", ok, err)
	}
	if ok, _ := s.KnownSourceJob(ctx, "greenhouse", "4497673110"); ok {
		t.Fatal("the id belongs to its source")
	}
}

func TestSetApplyURL(t *testing.T) {
	s, ctx := open(t), context.Background()
	id, _, err := s.UpsertJob(ctx, job("linkedin", "9", "Acme", "Go Engineer", "https://grnh.se/abc"))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetApplyURL(ctx, id, "https://boards.greenhouse.io/acme/jobs/1"); err != nil {
		t.Fatal(err)
	}
	j, err := s.Job(ctx, id)
	if err != nil || j.ApplyURL != "https://boards.greenhouse.io/acme/jobs/1" {
		t.Fatalf("apply url %q, %v", j.ApplyURL, err)
	}
	if err := s.SetApplyURL(ctx, id+100, "x"); err == nil {
		t.Error("unknown job accepted")
	}
}

// TestAggregatorLink: a job first seen on a board that links to its own
// page takes the employer's form from a later source, and keeps it.
func TestAggregatorLink(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	a, _, err := s.UpsertJob(ctx, job("himalayas", "h1", "Acme", "Go Developer", "https://himalayas.app/companies/acme/jobs/go-developer?utm_source=api"))
	if err != nil {
		t.Fatal(err)
	}
	b, created, err := s.UpsertJob(ctx, job("gupy", "42", "Acme", "Go Developer", "https://acme.gupy.io/jobs/42"))
	if err != nil || created || b != a {
		t.Fatalf("merge: id %d created %v err %v", b, created, err)
	}
	if _, _, err := s.UpsertJob(ctx, job("himalayas", "h1", "Acme", "Go Developer", "https://himalayas.app/companies/acme/jobs/go-developer?utm_source=api")); err != nil {
		t.Fatal(err)
	}
	got, _ := s.Job(ctx, a)
	if got.ApplyURL != "https://acme.gupy.io/jobs/42" || got.Source != "himalayas" {
		t.Fatalf("apply url %s (source %s)", got.ApplyURL, got.Source)
	}
	if !AggregatorURL("https://www.weworkremotely.com/remote-jobs/x") || AggregatorURL("https://jobs.lever.co/acme/x") {
		t.Error("AggregatorURL")
	}
}

func TestQueryYields(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	add := func(id, query string, score int, sent bool) {
		t.Helper()
		j := job("linkedin", id, "Co "+id, "Go Dev "+id, "https://www.linkedin.com/jobs/view/"+id)
		j.Query = query
		jobID, _, err := s.UpsertJob(ctx, j)
		if err != nil {
			t.Fatal(err)
		}
		if err := s.SaveScore(ctx, Score{JobID: jobID, Passed: score > 0, Score: score}); err != nil {
			t.Fatal(err)
		}
		if sent {
			if err := s.SetStatus(ctx, jobID, StatusApplied, "sent"); err != nil {
				t.Fatal(err)
			}
		}
	}
	add("1", "golang", 60, true)
	add("2", "golang", 40, false)
	add("3", "golang", 0, false)
	add("4", "backend golang", 0, false)
	add("5", "", 70, false) // stored before the query was kept
	// Seen again by another search: the first one keeps it.
	add("1", "backend golang", 60, false)

	got, err := s.QueryYields(ctx, "linkedin", 50)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got["golang"] != (QueryYield{Read: 3, Passed: 2, Good: 1, Sent: 1}) || got["backend golang"] != (QueryYield{Read: 1}) {
		t.Fatalf("yields: %+v", got)
	}
}
