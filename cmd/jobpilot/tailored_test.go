package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/victorcamposr/jobpilot/internal/guard"
)

// A resume older than the profile is tailored again; a hand-made one stays.
func TestTailoredFollowsTheProfile(t *testing.T) {
	dir := t.TempDir()
	edited := time.Now().Add(-time.Hour)
	write := func(name string, at time.Time) {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, at, at); err != nil {
			t.Fatal(err)
		}
	}
	write("profile.yaml", edited)
	write("out/1/Test-Person-CV-acme.pdf", edited.Add(-time.Minute))
	write("out/2/Test-Person-CV-acme.pdf", edited.Add(time.Minute))
	write("out/3/resume.pdf", edited.Add(-time.Minute))
	for id, want := range map[int64]bool{1: false, 2: true, 3: true, 4: false} {
		if got := tailored(dir, id); got != want {
			t.Errorf("job %d: tailored %v, want %v", id, got, want)
		}
	}

	// An outdated resume is never uploaded: the default one goes instead.
	write("default.pdf", edited)
	def := filepath.Join(dir, "default.pdf")
	for id, want := range map[int64]string{1: "default.pdf", 2: "Test-Person-CV-acme.pdf", 3: "resume.pdf", 4: "default.pdf"} {
		if pdf, _, _ := jobFiles(dir, id, guard.Settings{ResumeDefaultPDF: def}); filepath.Base(pdf) != want {
			t.Errorf("job %d: uploads %q, want %s", id, pdf, want)
		}
	}
}
