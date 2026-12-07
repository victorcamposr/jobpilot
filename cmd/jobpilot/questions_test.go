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
