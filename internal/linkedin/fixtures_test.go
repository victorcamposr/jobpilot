package linkedin

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/go-rod/rod"

	"github.com/victorcamposr/jobpilot/internal/browser"
)

// fixturePage serves a testdata file at path and opens it in a headless
// browser, or skips when no Edge or Chrome is installed.
func fixturePage(t *testing.T, file, path string) *rod.Page {
	t.Helper()
	if testing.Short() {
		t.Skip("short: no browser")
	}
	bin, err := browser.Find("")
	if err != nil {
		t.Skip("no browser:", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	t.Cleanup(cancel)
	b, err := browser.Launch(ctx, browser.Options{Bin: bin, ProfileDir: filepath.Join(t.TempDir(), "browser"), Mode: browser.Headless})
	if err != nil {
		t.Skip("browser did not start:", err)
	}
	t.Cleanup(func() { b.Close() })
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.ServeFile(w, r, filepath.Join("testdata", file))
	}))
	t.Cleanup(srv.Close)
	page, err := b.NewPage()
	if err != nil {
		t.Fatal(err)
	}
	if err := page.Timeout(20 * time.Second).Navigate(srv.URL + path); err != nil {
		t.Fatal(err)
	}
	if err := page.Timeout(20 * time.Second).WaitLoad(); err != nil {
		t.Fatal(err)
	}
	return page
}

func TestSearchFixture(t *testing.T) {
	page := fixturePage(t, "search.html", "/jobs/search-results/?currentJobId=4497673110&keywords=golang")
	cards, err := Cards(page)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, c := range cards {
		ids = append(ids, c.ID)
	}
	if strings.Join(ids, ",") != "4497673110,4462489072,4498563928" {
		t.Fatalf("cards: %v", ids)
	}
	if !strings.Contains(strings.Join(cards[0].Lines, " "), "Candidatura simplificada") {
		t.Errorf("card 0 lines: %q", cards[0].Lines)
	}
	d, err := ReadDetail(page)
	if err != nil {
		t.Fatal(err)
	}
	if !d.HasTopCard || d.JobID != "4497673110" {
		t.Fatalf("detail: %+v", d)
	}
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	p := Normalize(d, cards[0], now)
	if p.Title != "Golang Engineer - Remote Work" || p.Company != "INDI Staffing Services" || p.Location != "Brasil" ||
		p.Workplace != WorkplaceRemote || !p.EasyApply || p.ExternalURL != "" || p.Applicants != 62 ||
		!p.PostedAt.Equal(now.Add(-4*24*time.Hour)) {
		t.Fatalf("posting: %+v", p)
	}
	if !strings.HasPrefix(p.Description, "At INDI") || !strings.Contains(p.Description, "5+ years of experience in Golang") {
		t.Errorf("description: %.200q", p.Description)
	}
}

func TestViewFixture(t *testing.T) {
	page := fixturePage(t, "view.html", "/jobs/view/4462489072/")
	d, err := ReadDetail(page)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	p := Normalize(d, Card{}, now)
	if p.ID != "4462489072" || p.Title != "Staff Backend Software Engineer" || p.Company != "iFood" || p.Location != "Brasil" ||
		p.Workplace != WorkplaceRemote || p.EasyApply || p.ExternalURL != "https://carreiras.ifood.com.br/job/8693389002/" ||
		p.Applicants != 100 || !p.ApplicantsOver || p.PostedText != "Compartilhada há 2 dias" {
		t.Fatalf("posting: %+v", p)
	}
	// The saved page has the text box collapsed; the "more" button must not
	// leak into the description.
	if !strings.Contains(p.Description, "tecnologia de ponta") || strings.HasSuffix(p.Description, "mais") {
		t.Errorf("description tail: %q", p.Description[max(0, len(p.Description)-80):])
	}
}

// TestAppliedFixture is a posting already applied to: no apply button, and
// the "Status da candidatura" card below the top card.
func TestAppliedFixture(t *testing.T) {
	page := fixturePage(t, "view-applied.html", "/jobs/view/4497673110/")
	got, err := AppliedText(page)
	if err != nil || got != "Candidatura enviada" {
		t.Fatalf("applied text %q, %v", got, err)
	}
	d, err := ReadDetail(page)
	if err != nil {
		t.Fatal(err)
	}
	d.AlreadyText = got
	if p := Normalize(d, Card{}, time.Now()); !p.AlreadyApplied || p.EasyApply {
		t.Fatalf("posting: %+v", p)
	}
	// A posting that is still open says nothing.
	open := fixturePage(t, "view.html", "/jobs/view/4462489072/")
	if got, err := AppliedText(open); err != nil || got != "" {
		t.Errorf("open posting: applied text %q, %v", got, err)
	}
}

func TestAlreadyAppliedTexts(t *testing.T) {
	for _, s := range []string{"Candidatura enviada", "Sua candidatura foi enviada", "Your application was sent", "Applied", "Applied 3 days ago", "Candidatou-se"} {
		if !alreadyRe.MatchString(s) {
			t.Errorf("%q not seen as applied", s)
		}
	}
	for _, s := range []string{"Candidatura simplificada", "Apply", "Easy Apply", "Application status"} {
		if alreadyRe.MatchString(s) {
			t.Errorf("%q seen as applied", s)
		}
	}
}
