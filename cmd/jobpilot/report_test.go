package main

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/victorcamposr/jobpilot/internal/apply"
	"github.com/victorcamposr/jobpilot/internal/source"
	"github.com/victorcamposr/jobpilot/internal/store"
)

// seedReport records one sent application, one blocked job and a pause.
func seedReport(t *testing.T) {
	t.Helper()
	runOut(t, "rescore")
	ctx := context.Background()
	st, err := store.Open(ctx, dbPath(os.Getenv("JOBPILOT_HOME")))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	sent, _ := json.Marshal(apply.Result{Status: apply.StatusSubmitted, Adapter: "greenhouse",
		Filled: []apply.Filled{{Label: "Resume", Value: "file /home/ana/.jobpilot/out/1/Ana-CV-acme.pdf", Source: "resume"}}})
	if _, err := st.RecordApplyRun(ctx, store.ApplyRun{JobID: 1, Platform: "greenhouse", Live: true, Status: "submitted", Detail: sent}); err != nil {
		t.Fatal(err)
	}
	blocked, _ := json.Marshal(apply.Result{Status: apply.StatusNeedsInput, Unanswered: []apply.Question{
		{Label: "Why Initech?", Required: true},
		{Label: "Pronouns", Required: false},
	}})
	if _, err := st.RecordApplyRun(ctx, store.ApplyRun{JobID: 2, Platform: "lever", Status: "needs_input", Detail: blocked}); err != nil {
		t.Fatal(err)
	}
	if err := st.SetStatus(ctx, 2, store.StatusNeedsInput, "required questions without an answer"); err != nil {
		t.Fatal(err)
	}
	if err := st.PausePlatform(ctx, "gupy", time.Now().Add(48*time.Hour), "captcha"); err != nil {
		t.Fatal(err)
	}
}

func TestReport(t *testing.T) {
	setup(t)
	seedReport(t)
	dir := os.Getenv("JOBPILOT_HOME")
	out := runOut(t, "report")
	path := filepath.Join(dir, "out", "report-"+time.Now().Format("2006-01-02")+".md")
	if !strings.Contains(out, path) {
		t.Fatalf("report printed %q, want %s", out, path)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	md := string(data)
	for _, want := range []string{"# jobpilot report,", "## Applications sent (1)", "Desenvolvedor Go Pleno", "Ana-CV-acme.pdf",
		"### Questions to answer (1)", "Why Initech?", "and 1 optional question(s), left empty", "**gupy** paused until",
		"## Study gaps (top 10)", "Terraform", "Applications sent: 1 (greenhouse 1)", "Waiting for an answer: 1"} {
		if !strings.Contains(md, want) {
			t.Errorf("report is missing %q:\n%s", want, md)
		}
	}

	if err := os.WriteFile(filepath.Join(dir, "settings.yaml"), []byte("report:\n  lang: pt\n  gaps: 3\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runOut(t, "report", "--date", time.Now().Format("2006-01-02"))
	data, _ = os.ReadFile(path)
	md = string(data)
	for _, want := range []string{"# Relatório do jobpilot,", "## Candidaturas enviadas (1)", "### Perguntas para responder (1)",
		"pausada até", "## Lacunas para estudar (top 3)", "Candidaturas enviadas: 1"} {
		if !strings.Contains(md, want) {
			t.Errorf("pt report is missing %q:\n%s", want, md)
		}
	}

	// Another day has no application.
	runOut(t, "report", "--date", "2020-01-02")
	data, err = os.ReadFile(filepath.Join(dir, "out", "report-2020-01-02.md"))
	if err != nil || !strings.Contains(string(data), "## Candidaturas enviadas (0)") {
		t.Fatalf("old day: %v\n%s", err, data)
	}
}

func TestReportSettings(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.yaml")
	if s, err := loadReportSettings(path); err != nil || s.Lang != "en" || s.Gaps != 10 {
		t.Fatalf("defaults: %+v %v", s, err)
	}
	if err := os.WriteFile(path, []byte("report:\n  lang: fr\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadReportSettings(path); err == nil {
		t.Fatal("lang fr: want an error")
	}
	if s, err := loadReportSettings(filepath.Join("..", "..", "examples", "settings.yaml")); err != nil || s.Lang != "en" {
		t.Fatalf("example: %+v %v", s, err)
	}
}

func TestTaskXML(t *testing.T) {
	x, err := taskXML(taskSpec{User: `PC\ana`, Conhost: `C:\Windows\System32\conhost.exe`, Exe: `C:\Users\ana\go\bin\jobpilot.exe`,
		Home: `C:\data & more`, WorkDir: `C:\data & more`, Times: []string{"09:30", "15:30"}, Start: time.Date(2026, 12, 7, 0, 0, 0, 0, time.Local)})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"<StartBoundary>2026-12-07T09:30:00</StartBoundary>", "<StartBoundary>2026-12-07T15:30:00</StartBoundary>",
		"<LogonType>InteractiveToken</LogonType>", "<MultipleInstancesPolicy>IgnoreNew</MultipleInstancesPolicy>",
		`<Command>C:\Windows\System32\conhost.exe</Command>`,
		`<Arguments>--headless &#34;C:\Users\ana\go\bin\jobpilot.exe&#34; scheduled --home &#34;C:\data &amp; more&#34;</Arguments>`,
		`<UserId>PC\ana</UserId>`,
	} {
		if !strings.Contains(x, want) {
			t.Errorf("task XML is missing %s:\n%s", want, x)
		}
	}
	if _, err := taskXML(taskSpec{Times: []string{"9h"}}); err == nil {
		t.Error("bad time: want an error")
	}
	b := utf16LE("<a>\n")
	if b[0] != 0xFF || b[1] != 0xFE || b[2] != '<' || b[3] != 0 || len(b) != 2+2*5 {
		t.Errorf("utf16LE: % x", b)
	}
}

func TestScheduleSettings(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.yaml")
	if s, err := loadScheduleSettings(path); err != nil || strings.Join(s.Times, ",") != "09:30,15:30" {
		t.Fatalf("defaults: %+v %v", s, err)
	}
	if err := os.WriteFile(path, []byte("schedule:\n  times: [\"25:00\"]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadScheduleSettings(path); err == nil {
		t.Fatal("25:00: want an error")
	}
}

func TestRunLock(t *testing.T) {
	setup(t)
	dir := os.Getenv("JOBPILOT_HOME")
	// A lock held by a live process (this test) stops a second run.
	if err := os.WriteFile(filepath.Join(dir, "run.lock"), []byte(strconv.Itoa(os.Getpid())+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	err := run(context.Background(), []string{"run", "--no-fetch", "--dry-run"}, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "another jobpilot run is going on") {
		t.Fatalf("want the run lock error, got %v", err)
	}
}

func TestReportListsEveryJobWithoutAnAdapter(t *testing.T) {
	setup(t)
	dir := os.Getenv("JOBPILOT_HOME")
	ctx := context.Background()
	st, err := store.Open(ctx, dbPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	add := func(company, link string) {
		t.Helper()
		if _, _, err := st.UpsertJob(ctx, source.Job{Source: "remotar", ExternalID: company, Company: company, Title: "Desenvolvedor Go Pleno",
			Remote: true, Countries: []string{"Brazil"}, ApplyURL: link, Description: "Requisitos\n- Experiência com Go\n- Kafka"}); err != nil {
			t.Fatal(err)
		}
	}
	for i := range 12 {
		n := strconv.Itoa(i)
		add("Soylent "+n, "https://soylent"+n+".vagas.solides.com.br/vaga/"+n)
	}
	add("Hooli", "https://careers.hooli.example/jobs/1")
	add("Umbrella", "https://job-boards.greenhouse.io/umbrella/jobs/1")
	st.Close()
	if err := os.WriteFile(filepath.Join(dir, "settings.yaml"), []byte("run:\n  min_score: 0\nreport:\n  lang: pt\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runOut(t, "rescore")
	runOut(t, "report")
	data, err := os.ReadFile(filepath.Join(dir, "out", "report-"+time.Now().Format("2006-01-02")+".md"))
	if err != nil {
		t.Fatal(err)
	}
	_, sec, ok := strings.Cut(string(data), "### Vagas boas sem adaptador (14)")
	if !ok {
		t.Fatalf("no section with the 14 jobs (the 13 above and the one of setup):\n%s", data)
	}
	sec, _, _ = strings.Cut(sec, "\n###")
	if !strings.Contains(sec, "- **solides.com.br** (12)") || strings.Count(sec, ".vagas.solides.com.br/vaga/") != 12 ||
		!strings.Contains(sec, "careers.hooli.example") || strings.Contains(sec, "Umbrella") {
		t.Fatalf("section:\n%s", sec)
	}
	if strings.Index(sec, "solides") > strings.Index(sec, "hooli") {
		t.Fatal("the site with more jobs comes first")
	}
}
