package main

import (
	"os"
	"path/filepath"
	"testing"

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
	if s, err = loadRunSettings(path); err != nil || s.MinScore != 70 || s.Top != 3 {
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
	if s, err := linkedin.LoadSettings(path); err != nil || len(s.Queries) != 10 || len(s.ExtraLocations) != 1 || s.GeoID != "106057199" || s.PageDelayS.Max != 8 {
		t.Fatalf("linkedin: %+v %v", s, err)
	}
	if _, err := guard.LoadSettings(path); err != nil {
		t.Fatalf("guard: %v", err)
	}
}
