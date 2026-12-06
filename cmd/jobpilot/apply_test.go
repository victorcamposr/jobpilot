package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/victorcamposr/jobpilot/internal/guard"
)

func TestApplyAndBrowserErrors(t *testing.T) {
	setup(t)
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"apply"}, "one job id"},
		{[]string{"apply", "x"}, "bad job id"},
		{[]string{"apply", "1"}, "no adapter"},
		{[]string{"browser"}, "import|check"},
		{[]string{"browser", "bogus"}, "unknown browser command"},
		{[]string{"browser", "check", "--site", "nope"}, "unknown site"},
		{[]string{"browser", "import", "--from", "firefox"}, "firefox"},
	} {
		err := run(context.Background(), c.args, &bytes.Buffer{})
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("jobpilot %v: got %v, want an error with %q", c.args, err, c.want)
		}
	}
}

func TestJobFiles(t *testing.T) {
	dir := t.TempDir()
	def := filepath.Join(dir, "default.pdf")
	os.WriteFile(def, []byte("pdf"), 0o600)
	s := guard.Defaults()
	s.ResumeDefaultPDF = def
	pdf, docx, cover := jobFiles(dir, 7, s)
	if pdf != def || docx != "" || cover != "" {
		t.Fatalf("defaults: %q %q %q", pdf, docx, cover)
	}
	out := filepath.Join(dir, "out", "7")
	os.MkdirAll(out, 0o700)
	for _, f := range []string{"resume.pdf", "resume.docx", "cover_letter.txt"} {
		os.WriteFile(filepath.Join(out, f), []byte("x"), 0o600)
	}
	pdf, docx, cover = jobFiles(dir, 7, s)
	if pdf != filepath.Join(out, "resume.pdf") || docx != filepath.Join(out, "resume.docx") || cover != filepath.Join(out, "cover_letter.txt") {
		t.Fatalf("tailored: %q %q %q", pdf, docx, cover)
	}
}

func TestClassify(t *testing.T) {
	li := sites[0]
	cases := []struct {
		snap guard.Snapshot
		want string
	}{
		{guard.Snapshot{URL: "https://www.linkedin.com/feed/", Title: "Feed | LinkedIn", Text: "Start a post"}, sessionIn},
		{guard.Snapshot{URL: "https://www.linkedin.com/authwall?trk=x", Title: "Sign Up | LinkedIn"}, sessionOut},
		{guard.Snapshot{URL: "https://www.linkedin.com/checkpoint/challenge/abc", Title: "Security Verification | LinkedIn", Text: "Let's do a quick security check"}, sessionChallenge},
		{guard.Snapshot{URL: "https://www.linkedin.com/somewhere", Title: "LinkedIn"}, sessionUnknown},
	}
	for _, c := range cases {
		if got, why := classify(li, c.snap); got != c.want {
			t.Errorf("%s: %s (%s), want %s", c.snap.URL, got, why, c.want)
		}
	}
	gupy := sites[1]
	home := guard.Snapshot{URL: "https://portal.gupy.io/applications", Title: "Portal Gupy",
		Text: "Central de Empregabilidade Cadastrar CV grátis Entrar Buscar vagas"}
	if got, _ := classify(gupy, home); got != sessionOut {
		t.Errorf("gupy public home: %s, want %s", got, sessionOut)
	}
	blocked := guard.Snapshot{URL: "https://www.catho.com.br/area-candidato/", Title: "403 Forbidden", Text: "403 Forbidden"}
	if got, _ := classify(sites[4], blocked); got != sessionChallenge {
		t.Errorf("catho 403: %s, want %s", got, sessionChallenge)
	}
}
