package apply

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/go-rod/rod"

	"github.com/victorcamposr/jobpilot/internal/apply/answer"
	"github.com/victorcamposr/jobpilot/internal/browser"
	"github.com/victorcamposr/jobpilot/internal/guard"
	"github.com/victorcamposr/jobpilot/internal/profile"
)

// startBrowser launches a headless browser on a throwaway profile, or skips
// the test when no Edge or Chrome is installed.
func startBrowser(t *testing.T) (*browser.Browser, string) {
	t.Helper()
	if testing.Short() {
		t.Skip("short: no browser")
	}
	bin, err := browser.Find("")
	if err != nil {
		t.Skip("no browser:", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	t.Cleanup(cancel)
	b, err := browser.Launch(ctx, browser.Options{Bin: bin, ProfileDir: filepath.Join(t.TempDir(), "browser"), Mode: browser.Headless})
	if err != nil {
		t.Skip("browser did not start:", err)
	}
	t.Cleanup(func() { b.Close() })
	srv := httptest.NewServer(http.FileServer(http.Dir("testdata")))
	t.Cleanup(srv.Close)
	return b, srv.URL
}

func examples(t *testing.T) (*profile.Profile, *profile.Answers) {
	t.Helper()
	p, a, err := profile.Load(filepath.Join("..", "..", "examples"))
	if err != nil {
		t.Fatal(err)
	}
	return p, a
}

func open(t *testing.T, b *browser.Browser, url string) *rod.Page {
	t.Helper()
	page, err := b.NewPage()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { page.Close() })
	if err := page.Timeout(20 * time.Second).Navigate(url); err != nil {
		t.Fatal(err)
	}
	if err := page.Timeout(20 * time.Second).WaitLoad(); err != nil {
		t.Fatal(err)
	}
	return page
}

type wantField struct {
	label    string // prefix of the discovered label
	kind     answer.Kind
	required bool
}

func TestDiscoverFixtures(t *testing.T) {
	b, base := startBrowser(t)
	cases := []struct {
		file string
		spec FormSpec
		want []wantField
		min  int
	}{
		{"greenhouse-pt.html", greenhouseSpec, []wantField{
			{"Nome", answer.KindText, true},
			{"Sobrenome", answer.KindText, true},
			{"E-mail", answer.KindText, true},
			{"País", answer.KindCombobox, true},
			{"Telefone", answer.KindTel, true},
			{"Localização (Cidade)", answer.KindCombobox, true},
			{"Currículo/CV", answer.KindFile, true},
			{"Carta de apresentação", answer.KindFile, false},
			{"Qual é o seu CPF?", answer.KindText, true},
			{"Qual é a sua pretensão salarial?", answer.KindCombobox, true},
			{"Como você conheceu a nossa empresa?", answer.KindCheckbox, true},
			{"Se sim, informe o e-mail corporativo", answer.KindText, false},
		}, 15},
		{"greenhouse-en.html", greenhouseSpec, []wantField{
			{"First Name", answer.KindText, true},
			{"Location (City)", answer.KindCombobox, true},
			{"Please select your Country Phone Code", answer.KindCombobox, true},
			{"How many years of experience do you have working with Node.js or Golang?", answer.KindText, true},
			{"What is your expected base salary for this role?", answer.KindText, true},
			{"Personal pronoun", answer.KindCheckbox, false},
		}, 20},
		{"lever.html", leverSpec, []wantField{
			{"Resume/CV", answer.KindFile, false},
			{"Full name", answer.KindText, true},
			{"Email", answer.KindEmail, true},
			{"Phone", answer.KindText, false},
			{"Current location", answer.KindText, false},
			{"Current company", answer.KindText, false},
			{"LinkedIn URL", answer.KindText, false},
			{"GitHub URL", answer.KindText, false},
		}, 10},
		{"ashby.html", ashbySpec, []wantField{
			{"Name", answer.KindText, true},
			{"Phone", answer.KindTel, true},
			{"Email", answer.KindEmail, true},
			{"Location", answer.KindCombobox, true},
			{"Resume", answer.KindFile, true},
			{"What excites you about the opportunity", answer.KindTextarea, true},
			{"What is your conversational English Level?", answer.KindRadio, true},
			{"Interview Recording Consent", answer.KindRadio, true},
			{"Do you agree to allow", answer.KindCheckbox, false},
		}, 10},
		{"ashby-yesno.html", ashbySpec, []wantField{
			{"Can you work as a sole proprietor", answer.KindButtons, true},
			{"Which country", answer.KindText, true},
		}, 2},
	}
	for _, c := range cases {
		t.Run(c.file, func(t *testing.T) {
			page := open(t, b, base+"/"+c.file)
			fields, err := Discover(page, c.spec)
			if err != nil {
				t.Fatal(err)
			}
			if c.file == "ashby-yesno.html" && len(fields) != 2 {
				t.Errorf("found %d fields, want 2 (the group's hidden checkbox is not a field)", len(fields))
			}
			if len(fields) < c.min {
				t.Errorf("found %d fields, want at least %d", len(fields), c.min)
			}
			for _, w := range c.want {
				var got *formField
				for i := range fields {
					if strings.HasPrefix(fields[i].Label, w.label) {
						got = &fields[i]
						break
					}
				}
				if got == nil {
					var labels []string
					for _, f := range fields {
						labels = append(labels, f.Label)
					}
					t.Errorf("no field %q; found: %q", w.label, labels)
					continue
				}
				if got.Kind != w.kind || got.Required != w.required {
					t.Errorf("%q: kind %s required %v, want %s %v", w.label, got.Kind, got.Required, w.kind, w.required)
				}
			}
		})
	}
}

// TestFillFixtures fills the static forms with the example profile and reads
// the typed values back from the page. Type-to-search lists need the site's
// scripts, so they end up unanswered here.
func TestFillFixtures(t *testing.T) {
	b, base := startBrowser(t)
	p, a := examples(t)
	dir := t.TempDir()
	pdf := filepath.Join(dir, "resume.pdf")
	os.WriteFile(pdf, []byte("%PDF-1.4\n"), 0o600)

	cases := []struct {
		file string
		spec FormSpec
		want map[string]string // label prefix -> value in the page
	}{
		{"greenhouse-pt.html", greenhouseSpec, map[string]string{
			"Nome": "Ana", "Sobrenome": "Example", "E-mail": "ana@example.com", "Telefone": "+55 31 90000-0000",
			"Qual é o seu perfil do Linkedin?": "https://www.linkedin.com/in/ana-example",
		}},
		{"greenhouse-en.html", greenhouseSpec, map[string]string{
			"First Name": "Ana", "Last Name": "Example",
			"How many years of experience do you have working with Node.js or Golang?": "3", // years_go in the example answers caps Go
			"What is your expected base salary for this role?":                         "R$ 1,200 to R$ 1,500 per month (CLT)",
		}},
		{"lever.html", leverSpec, map[string]string{
			"Full name": "Ana Example", "Email": "ana@example.com", "Current location": "Belo Horizonte, Brazil, Brazil",
			"GitHub URL": "https://github.com/ana-example",
		}},
		{"ashby.html", ashbySpec, map[string]string{
			"Name": "Ana Example", "Email": "ana@example.com", "Phone": "+55 31 90000-0000",
		}},
	}
	for _, c := range cases {
		t.Run(c.file, func(t *testing.T) {
			page := open(t, b, base+"/"+c.file)
			in := Input{Job: Job{Job: answer.Job{ID: 1, Company: "Acme", Title: "Go Engineer", Description: "Remote Go role."}},
				Profile: p, Answers: a, ResumePDF: pdf, DryRun: true, Pacer: guard.NoPacing(),
				Now: func() time.Time { return time.Date(2026, 12, 6, 0, 0, 0, 0, time.UTC) }}
			var res Result
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			defer cancel()
			if err := FillForm(ctx, page, c.spec, in, &res); err != nil {
				t.Fatal(err)
			}
			filled := map[string]string{}
			for _, f := range res.Filled {
				filled[f.Label] = f.Value
			}
			fields, _ := Discover(page, c.spec)
			for prefix, want := range c.want {
				found := false
				for _, f := range fields {
					if !strings.HasPrefix(f.Label, prefix) {
						continue
					}
					found = true
					el, err := page.Element(`[data-jp="` + f.ID + `"]`)
					if err != nil {
						t.Fatal(err)
					}
					v := el.MustProperty("value").String()
					if v != want {
						t.Errorf("%q holds %q, want %q (report: %q)", prefix, v, want, filled[f.Label])
					}
					break
				}
				if !found {
					t.Errorf("field %q not found", prefix)
				}
			}
			for _, f := range res.Filled {
				if strings.Contains(strings.ToLower(f.Label), "submit") {
					t.Errorf("filled a submit control: %+v", f)
				}
			}
		})
	}
}

func TestAdapterMatch(t *testing.T) {
	cases := map[string]string{
		"https://job-boards.greenhouse.io/stone/jobs/8043839003":                         "greenhouse",
		"https://boards.greenhouse.io/embed/job_app?for=stone&token=1":                   "greenhouse",
		"https://careers.example.com/jobs?gh_jid=123":                                    "greenhouse",
		"https://jobs.lever.co/kavak/54dbbe1f-8df2-47a4-888c-9e9801fe9edc":               "lever",
		"https://jobs.ashbyhq.com/addi/7365e947-c71f-4509-8392-9fa2cee37749":             "ashby",
		"https://apply.workable.com/acme/j/ABC123/":                                      "",
		"https://www.linkedin.com/jobs/view/4497673110/":                                 "linkedin",
		"https://www.jobbol.com.br/vaga/123?cidade=x":                                    "jobbol",
		"https://careers.example.com/jobs/123":                                           "",
		"https://jobs.ashbyhq.com.evil.example/x":                                        "",
		"https://www.example.com/careers?ashby_jid=607b1bdb-9bef-47e1-a2a1-174a205c8b35": "ashby",
		"https://job-boards.greenhouse.io.evil.example/stone/jobs/8043839003?x=1":        "",
	}
	for u, want := range cases {
		got := ""
		if a, ok := For(u); ok {
			got = a.Name()
		}
		if got != want {
			t.Errorf("%s: adapter %q, want %q", u, got, want)
		}
	}
	if got := withSuffix("https://jobs.lever.co/kavak/abc/?lever-source=x", "/apply"); got != "https://jobs.lever.co/kavak/abc/apply?lever-source=x" {
		t.Errorf("withSuffix = %s", got)
	}
	jid := "607b1bdb-9bef-47e1-a2a1-174a205c8b35"
	for src, want := range map[string]string{
		"https://jobs.ashbyhq.com/acme/embed?version=2": "https://jobs.ashbyhq.com/acme/" + jid,
		"https://jobs.ashbyhq.com/acme":                 "https://jobs.ashbyhq.com/acme/" + jid,
		"https://jobs.ashbyhq.com/embed?org=acme":       "",
		"https://evil.example/acme/embed":               "",
	} {
		got, _ := ashbyPosting(src, jid)
		if got != want {
			t.Errorf("ashbyPosting(%s) = %q, want %q", src, got, want)
		}
	}
	if _, ok := ashbyPosting("https://jobs.ashbyhq.com/acme/embed", "../x"); ok {
		t.Error("ashbyPosting accepted a bad job id")
	}
	if got := withSuffix("https://jobs.ashbyhq.com/addi/abc/application", "/application"); got != "https://jobs.ashbyhq.com/addi/abc/application" {
		t.Errorf("withSuffix twice = %s", got)
	}
}

func TestGreenhouseHostedForm(t *testing.T) {
	for _, c := range []struct{ page, links, want string }{
		{"https://careers.example.com/jobs?gh_jid=8325794", "",
			"https://boards.greenhouse.io/embed/job_app?token=8325794"},
		{"https://www.example.com/careers/positions/8368072?gh_jid=8368072&gh_src=abc",
			"https://boards.greenhouse.io/embed/job_board/js?for=acme&v=2 https://example.com/",
			"https://job-boards.greenhouse.io/embed/job_app?for=acme&token=8368072"},
		{"https://www.example.com/careers/jobs/e_board/4732902006?gh_jid=4732902006",
			"https://cdn.example.com/x.js https://job-boards.greenhouse.io/acme-co/jobs/4732902006",
			"https://job-boards.greenhouse.io/embed/job_app?for=acme-co&token=4732902006"},
	} {
		got, ok := greenhouseHostedForm(c.page, greenhouseBoardIn(c.links))
		if !ok || got != c.want {
			t.Errorf("%s: %q %v, want %q", c.page, got, ok, c.want)
		}
	}
	for _, bad := range []string{"https://example.com/jobs", "https://example.com/jobs?gh_jid=abc", "::"} {
		if got, ok := greenhouseHostedForm(bad, ""); ok {
			t.Errorf("%s: %q, want none", bad, got)
		}
	}
}
