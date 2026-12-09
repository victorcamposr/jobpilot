package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/victorcamposr/jobpilot/internal/llm"
	"github.com/victorcamposr/jobpilot/internal/resume"
	"github.com/victorcamposr/jobpilot/internal/source"
	"github.com/victorcamposr/jobpilot/internal/store"
)

// setup copies the example profile into a temp data dir and stores two jobs.
func setup(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("JOBPILOT_HOME", dir)
	for _, f := range []string{"profile.yaml", "answers.yaml", "companies.yaml"} {
		data, err := os.ReadFile(filepath.Join("..", "..", "examples", f))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, f), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	ctx := context.Background()
	st, err := store.Open(ctx, dbPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	jobs := []source.Job{
		{Source: "backend-br", ExternalID: "1", Company: "Acme", Title: "Desenvolvedor Go Pleno", Remote: true,
			Countries: []string{"Brazil"}, ApplyURL: "https://example.com/1",
			Description: "Requisitos\n- Experiência com Go\n- Kafka e Terraform\nDiferenciais\n- Elixir"},
		{Source: "remoteok", ExternalID: "2", Company: "Initech", Title: "Sales Manager", Remote: true,
			ApplyURL: "https://example.com/2", Description: "Sell things."},
	}
	for _, j := range jobs {
		if _, _, err := st.UpsertJob(ctx, j); err != nil {
			t.Fatal(err)
		}
	}
}

func runOut(t *testing.T, args ...string) string {
	t.Helper()
	var buf bytes.Buffer
	if err := run(context.Background(), args, &buf); err != nil {
		t.Fatalf("jobpilot %v: %v", args, err)
	}
	return buf.String()
}

func TestCommands(t *testing.T) {
	setup(t)
	if out := runOut(t, "rescore"); !strings.Contains(out, "2 jobs scored, 1 pass") {
		t.Fatalf("rescore: %s", out)
	}
	out := runOut(t, "list")
	if !strings.Contains(out, "Desenvolvedor Go Pleno") || strings.Contains(out, "Sales Manager") {
		t.Fatalf("list: %s", out)
	}
	if out := runOut(t, "list", "--all"); !strings.Contains(out, "Sales Manager") || !strings.Contains(out, "no Go") {
		t.Fatalf("list --all: %s", out)
	}
	if out := runOut(t, "list", "--status", "applied"); !strings.Contains(out, "no jobs") {
		t.Fatalf("list --status: %s", out)
	}
	out = runOut(t, "show", "1")
	for _, want := range []string{"passes the filter", "Score breakdown", "Kafka", "Gaps: Terraform (required), Elixir (nice)"} {
		if !strings.Contains(out, want) {
			t.Fatalf("show is missing %q:\n%s", want, out)
		}
	}
	out = runOut(t, "gaps")
	if !strings.Contains(out, "1 matched jobs") || !strings.Contains(out, "Terraform") {
		t.Fatalf("gaps: %s", out)
	}
}

func TestSkip(t *testing.T) {
	setup(t)
	runOut(t, "rescore")
	out := runOut(t, "skip", "1", "--reason", "needs on-call SRE time")
	if !strings.Contains(out, "job 1 (Acme: Desenvolvedor Go Pleno) skipped") {
		t.Fatalf("skip: %s", out)
	}
	if out := runOut(t, "list", "--status", "skipped"); !strings.Contains(out, "Desenvolvedor Go Pleno") {
		t.Fatalf("list --status skipped: %s", out)
	}
	for _, args := range [][]string{{"skip", "1"}, {"skip", "--reason", "x"}, {"skip", "99", "--reason", "x"}} {
		if err := run(context.Background(), args, &bytes.Buffer{}); err == nil {
			t.Errorf("jobpilot %v: want an error", args)
		}
	}
}

func TestErrors(t *testing.T) {
	setup(t)
	var buf bytes.Buffer
	for _, args := range [][]string{{"bogus"}, {"show"}, {"show", "99"}, {"list", "--status", "nope"}, {"fetch", "--source", "nope"}, {"tailor"}, {"tailor", "1", "--lang", "fr"}} {
		if err := run(context.Background(), args, &buf); err == nil {
			t.Errorf("jobpilot %v: want an error", args)
		}
	}
}

func TestMissingProfile(t *testing.T) {
	t.Setenv("JOBPILOT_HOME", t.TempDir())
	err := run(context.Background(), []string{"list"}, &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "examples/profile.yaml") {
		t.Fatalf("want a hint to copy the examples, got %v", err)
	}
}

func TestTailor(t *testing.T) {
	if _, err := resume.FindBrowser(); err != nil {
		t.Skip(err)
	}
	setup(t)
	runOut(t, "rescore")
	fake := &llm.Fake{Reply: `{"headline": "Backend Engineer (Go)",
		"summary": [{"text": "Desenvolvedor back-end em Go, autor do serviço de liquidação que paga os lojistas toda noite.", "fact_ids": ["acme-payments"]}],
		"entries": [{"id": "acme", "bullets": [
			{"text": "Construí em Go o serviço de liquidação que paga os lojistas toda noite.", "fact_ids": ["acme-payments"]},
			{"text": "Reduzi a latência p99 com Kafka de 800 ms para 120 ms.", "fact_ids": ["acme-latency"]}]}]}`}
	prev := newProvider
	newProvider = func(llm.Config) (llm.Provider, string, error) { return fake, "fake", nil }
	t.Cleanup(func() { newProvider = prev })

	out := runOut(t, "tailor", "--top", "5")
	if !strings.Contains(out, "#1 ") || !strings.Contains(out, "pt llm | 1 refused") || strings.Contains(out, "#2 ") {
		t.Fatalf("tailor: %s", out)
	}
	dir := filepath.Join(os.Getenv("JOBPILOT_HOME"), "out", "1")
	for _, f := range []string{"Ana-Example-CV-acme.html", "Ana-Example-CV-acme.pdf", "Ana-Example-CV-acme.docx", "report.md"} {
		if fi, err := os.Stat(filepath.Join(dir, f)); err != nil || fi.Size() == 0 {
			t.Errorf("%s: %v", f, err)
		}
	}
	report, _ := os.ReadFile(filepath.Join(dir, "report.md"))
	for _, want := range []string{"claims Kafka, a skill still being studied", "pdf: pass", "docx: pass", "Gaps (the profile lacks them): Terraform"} {
		if !strings.Contains(string(report), want) {
			t.Errorf("report lacks %q:\n%s", want, report)
		}
	}
	if out := runOut(t, "list", "--status", "tailored"); !strings.Contains(out, "Desenvolvedor Go Pleno") {
		t.Errorf("status not tailored: %s", out)
	}
	if len(fake.Calls()) != 1 || !strings.Contains(fake.Calls()[0].Prompt, "acme-payments") {
		t.Errorf("LLM calls: %d", len(fake.Calls()))
	}
	// Deterministic mode makes no LLM call.
	runOut(t, "tailor", "1", "--no-llm")
	if len(fake.Calls()) != 1 {
		t.Errorf("--no-llm called the LLM")
	}
}
