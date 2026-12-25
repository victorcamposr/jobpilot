package main

import (
	"os"
	"regexp"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/victorcamposr/jobpilot/internal/apply"
	"github.com/victorcamposr/jobpilot/internal/store"
)

func TestSaveQuestions(t *testing.T) {
	dir := t.TempDir()
	q := "Você tem disponibilidade para começar às 5h (CET)?"
	res := apply.Result{Unanswered: []apply.Question{
		{Label: q, Kind: "radio", Required: true, Options: []string{"Yes", "No"}},
		{Label: "Optional note", Kind: "text"},
		{Label: "Resume", Kind: "file", Required: true},
	}}
	job := store.JobRecord{ID: 7, Company: "Acme", Title: "Go Developer"}
	if n, err := saveQuestions(dir, job, res); err != nil || n != 1 {
		t.Fatalf("first save: %d %v", n, err)
	}
	job.ID = 8
	if n, err := saveQuestions(dir, job, res); err != nil || n != 1 {
		t.Fatalf("second save: %d %v", n, err)
	}
	data, err := os.ReadFile(questionsPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(data), "# Required questions") {
		t.Errorf("no header: %.80s", data)
	}
	var list []pendingQuestion
	if err := yaml.Unmarshal(data, &list); err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || len(list[0].Jobs) != 2 || len(list[0].Options) != 2 || list[0].Question != q {
		t.Fatalf("list: %+v", list)
	}
	if !regexp.MustCompile(list[0].Match).MatchString(strings.ToUpper(q)) {
		t.Errorf("match %q does not match the question", list[0].Match)
	}
}

func TestPruneQuestions(t *testing.T) {
	dir := t.TempDir()
	if n, err := pruneQuestions(dir, nil); n != 0 || err != nil {
		t.Fatalf("no file: %d %v", n, err)
	}
	for id, qs := range map[int64][]string{7: {"Both", "Only seven"}, 8: {"Both", "Only eight"}} {
		var res apply.Result
		for _, q := range qs {
			res.Unanswered = append(res.Unanswered, apply.Question{Label: q, Kind: "text", Required: true})
		}
		if _, err := saveQuestions(dir, store.JobRecord{ID: id, Company: "Acme", Title: "Go Developer"}, res); err != nil {
			t.Fatal(err)
		}
	}
	waiting := waitingJobs([]store.ListRow{
		{ID: 7, Passed: true, Status: store.StatusNeedsInput},
		{ID: 8, Passed: false, Status: store.StatusNeedsInput}, // the filter dropped it
	})
	if n, err := pruneQuestions(dir, waiting); n != 1 || err != nil {
		t.Fatalf("pruned %d %v, want 1", n, err)
	}
	data, _ := os.ReadFile(questionsPath(dir))
	var list []pendingQuestion
	if err := yaml.Unmarshal(data, &list); err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 {
		t.Fatalf("list: %+v", list)
	}
	for _, q := range list {
		if len(q.Jobs) != 1 || !strings.HasSuffix(q.Jobs[0], "(#7)") {
			t.Errorf("%s: jobs %v", q.Question, q.Jobs)
		}
	}
}
