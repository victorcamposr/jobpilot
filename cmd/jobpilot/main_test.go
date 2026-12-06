package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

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

func TestErrors(t *testing.T) {
	setup(t)
	var buf bytes.Buffer
	for _, args := range [][]string{{"bogus"}, {"show"}, {"show", "99"}, {"list", "--status", "nope"}, {"fetch", "--source", "nope"}} {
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
