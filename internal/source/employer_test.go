package source

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
)

func TestEmployerFinder(t *testing.T) {
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		switch r.URL.Path {
		case "/board/linked":
			fmt.Fprint(w, `<a href="https://job-boards.greenhouse.io/acme/jobs/123">Apply</a> <a href="https://job-boards.greenhouse.io/acme/jobs/123">Apply again</a>`)
		case "/board/two-links":
			fmt.Fprint(w, `https://jobs.lever.co/a/11111111-2222-3333-4444-555555555555 https://jobs.lever.co/b/11111111-2222-3333-4444-555555555555`)
		case "/board/locked":
			fmt.Fprint(w, `<a href="/register">Create an account to apply</a>`)
		case "/v1/boards/acmesoftware/jobs":
			fmt.Fprint(w, `{"jobs":[{"id":1,"title":"Senior Backend Engineer (Go)","absolute_url":"https://job-boards.greenhouse.io/acmesoftware/jobs/1"},
				{"id":2,"title":"Backend Engineer (Go), Workflow","absolute_url":"https://job-boards.greenhouse.io/acmesoftware/jobs/2"}]}`)
		case "/job-posts/public/pages":
			if r.Header.Get("X-Tenant") != "mksoft" {
				fmt.Fprint(w, `{"jobsPage":[]}`)
				return
			}
			fmt.Fprint(w, `{"tenantName":"MK Soft","jobsPage":[{"jobId":"9a71f5cf","displayName":"Pessoa Desenvolvedora Sénior - Go ","status":"published","workplaceType":"Remote"}]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	f := &EmployerFinder{Client: testClient(), GreenhouseURL: srv.URL, LeverURL: srv.URL, AshbyURL: srv.URL, InhireURL: srv.URL}
	ctx := context.Background()

	u, how, err := f.Find(ctx, srv.URL+"/board/linked", "Acme", "Dev")
	if err != nil || u != "https://job-boards.greenhouse.io/acme/jobs/123" || how != "link on the board page" {
		t.Fatalf("linked: %q %q %v", u, how, err)
	}
	// Two different ATS links: not trusted; the boards are asked instead.
	paths = nil
	u, how, err = f.Find(ctx, srv.URL+"/board/two-links", "Acme Software, Inc.", "Backend Engineer (Go) - Workflow")
	if err != nil || u != "https://job-boards.greenhouse.io/acmesoftware/jobs/2" || how != "greenhouse board acmesoftware" {
		t.Fatalf("board: %q %q %v (paths %v)", u, how, err, paths)
	}
	// A title the board does not have exactly (the senior one) is no match.
	if u, _, err := f.Find(ctx, srv.URL+"/board/locked", "Acme Software", "Backend Engineer (Go)"); !errors.Is(err, ErrNoEmployerLink) {
		t.Fatalf("near title matched: %q %v", u, err)
	}
	// inhire.app: the tenant is the company slug; its accents are
	// combining marks.
	u, how, err = f.Find(ctx, srv.URL+"/board/locked", "MK Soft", "Pessoa Desenvolvedora Sênior - Go")
	if err != nil || u != "https://mksoft.inhire.app/vagas/9a71f5cf/pessoa-desenvolvedora-senior-go" || how != "inhire board mksoft" {
		t.Fatalf("inhire: %q %q %v", u, how, err)
	}
}

func TestCompanySlugs(t *testing.T) {
	cases := map[string][]string{
		"GitLab":                          {"gitlab"},
		"Kruger NearShore LLC - Rekluti":  {"krugernearshorerekluti", "kruger-nearshore-rekluti", "kruger"},
		"ASAPTECH TECNOLOGIA EM SOFTWARE": {"asaptechtecnologiaemsoftware", "asaptech-tecnologia-em-software", "asaptech"},
		"Inc.":                            nil,
		"ília":                            {"ilia"},
	}
	for in, want := range cases {
		if got := CompanySlugs(in); !reflect.DeepEqual(got, want) {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
	if TitleKey("Desenvolvedor(a) Back-end  Pleno ") != "desenvolvedor a back end pleno" {
		t.Errorf("TitleKey: %q", TitleKey("Desenvolvedor(a) Back-end  Pleno "))
	}
}
