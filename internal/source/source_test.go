package source

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// serve answers each path with a fixture from testdata and records the
// requests it saw.
type fixtureServer struct {
	*httptest.Server
	paths  map[string]string // path -> fixture file, "" for 404
	agents atomic.Value
	hits   atomic.Int32
}

func newFixtureServer(t *testing.T, paths map[string]string) *fixtureServer {
	t.Helper()
	fs := &fixtureServer{paths: paths}
	fs.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fs.hits.Add(1)
		fs.agents.Store(r.UserAgent())
		file, ok := paths[r.URL.Path]
		if !ok || file == "" {
			http.NotFound(w, r)
			return
		}
		data, err := os.ReadFile(filepath.Join("testdata", file))
		if err != nil {
			t.Errorf("fixture %s: %v", file, err)
			http.Error(w, err.Error(), 500)
			return
		}
		_, _ = w.Write(data)
	}))
	t.Cleanup(fs.Close)
	return fs
}

func testClient() *Client {
	return &Client{HTTP: &http.Client{Timeout: 5 * time.Second}}
}

func find(t *testing.T, jobs []Job, title string) Job {
	t.Helper()
	for _, j := range jobs {
		if j.Title == title {
			return j
		}
	}
	t.Fatalf("no job titled %q in %d jobs", title, len(jobs))
	return Job{}
}

func TestGreenhouse(t *testing.T) {
	srv := newFixtureServer(t, map[string]string{"/v1/boards/stone/jobs": "greenhouse.json", "/v1/boards/gone/jobs": ""})
	g := &Greenhouse{Client: testClient(), Companies: []string{"stone", "gone"}, BaseURL: srv.URL}
	jobs, err := g.Fetch(context.Background())
	if err == nil || !strings.Contains(err.Error(), "gone") {
		t.Fatalf("a missing board should be reported, got %v", err)
	}
	if len(jobs) != 3 {
		t.Fatalf("got %d jobs, want 3 despite the failing board", len(jobs))
	}
	j := find(t, jobs, "SOFTWARE ENGINEER GO PLENO")
	if j.Company != "Stone" || !j.Remote || j.ExternalID != "stone:8041720003" || !j.LocalCompany {
		t.Fatalf("job: %+v", j)
	}
	if strings.Contains(j.Description, "<") || strings.Contains(j.Description, "&lt;") || !strings.Contains(j.Description, "Sobre a Stone") {
		t.Fatalf("description not stripped: %.200q", j.Description)
	}
	if j.PostedAt.IsZero() || len(j.Raw) == 0 {
		t.Fatal("posted_at and raw must be set")
	}
	office := find(t, jobs, "Account Executive – Cobertura de Carteira Farming [Inside]")
	if office.Remote {
		t.Fatal("an office job in São Paulo is not remote")
	}
	g.RemoteOnly = true
	if remote, _ := g.Fetch(context.Background()); len(remote) != 2 || !remote[0].Remote || !remote[1].Remote {
		t.Fatalf("got %d jobs, want the 2 remote ones", len(remote))
	}
	if ua, _ := srv.agents.Load().(string); !strings.HasPrefix(ua, "jobpilot/") {
		t.Fatalf("user agent %q", ua)
	}
}

func TestLever(t *testing.T) {
	srv := newFixtureServer(t, map[string]string{"/v0/postings/kavak": "lever.json"})
	jobs, err := (&Lever{Client: testClient(), Companies: []string{"kavak"}, BaseURL: srv.URL}).Fetch(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(jobs) != 3 {
		t.Fatalf("got %d jobs", len(jobs))
	}
	j := jobs[0]
	if j.Company != "Kavak" || j.Title != "Senior Software Engineer" || j.Remote || !slices.Contains(j.Countries, "AR") {
		t.Fatalf("job: %+v", j)
	}
	if !strings.HasPrefix(j.ApplyURL, "https://jobs.lever.co/kavak/") || !strings.Contains(j.Description, "Go") {
		t.Fatalf("apply url %q or description without the lists", j.ApplyURL)
	}
}

func TestAshby(t *testing.T) {
	srv := newFixtureServer(t, map[string]string{"/posting-api/job-board/nubank": "ashby.json"})
	jobs, err := (&Ashby{Client: testClient(), Companies: []string{"nubank"}, BaseURL: srv.URL}).Fetch(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(jobs) != 2 {
		t.Fatalf("got %d jobs", len(jobs))
	}
	j := jobs[0]
	// isRemote is true in the payload, but workplaceType says Hybrid.
	if j.Remote || j.Company != "Nubank" || !slices.Contains(j.Countries, "Brazil") || !slices.Contains(j.Countries, "United States") {
		t.Fatalf("job: %+v", j)
	}
}

func TestWorkable(t *testing.T) {
	srv := newFixtureServer(t, map[string]string{"/api/v1/widget/accounts/acme": "workable.json"})
	jobs, err := (&Workable{Client: testClient(), Companies: []string{"acme"}, BaseURL: srv.URL}).Fetch(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	// The fixture lists "Cloud DevOps Engineer" twice (Argentina and
	// Brazil) with one shortcode: it is one job with both countries.
	if len(jobs) != 2 {
		t.Fatalf("got %d jobs, want 2", len(jobs))
	}
	if j := jobs[0]; j.Company != "Azumo" || !j.Remote || !slices.Equal(j.Countries, []string{"Argentina", "Brazil"}) || j.PostedAt.IsZero() {
		t.Fatalf("job: %+v", j)
	}
	for _, j := range jobs {
		if j.Company == "" || j.Title == "" || j.ApplyURL == "" || !strings.HasPrefix(j.ExternalID, "acme:") {
			t.Fatalf("job: %+v", j)
		}
		if strings.Contains(j.Description, "<p") {
			t.Fatalf("description not stripped: %.100q", j.Description)
		}
	}
}

func TestBackendBR(t *testing.T) {
	var srv *httptest.Server
	var auth atomic.Value
	page2 := false
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth.Store(r.Header.Get("Authorization"))
		if r.URL.Query().Get("page") == "2" {
			page2 = true
			_, _ = w.Write([]byte(`[{"id":1,"number":7,"title":"PR","html_url":"x","pull_request":{"url":"x"}}]`))
			return
		}
		if r.URL.Query().Get("labels") != "Go" || r.URL.Query().Get("state") != "open" {
			t.Errorf("query %s", r.URL.RawQuery)
		}
		w.Header().Set("Link", `<`+srv.URL+`/repos/backend-br/vagas/issues?page=2>; rel="next", <x>; rel="last"`)
		data, _ := os.ReadFile("testdata/backendbr.json")
		_, _ = w.Write(data)
	}))
	defer srv.Close()

	jobs, err := (&BackendBR{Client: testClient(), Token: "t0k", BaseURL: srv.URL}).Fetch(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !page2 {
		t.Fatal("the next page was not followed")
	}
	if got := auth.Load(); got != "Bearer t0k" {
		t.Fatalf("authorization %q", got)
	}
	if len(jobs) != 3 {
		t.Fatalf("got %d jobs, the pull request must be skipped", len(jobs))
	}
	j := find(t, jobs, "Sr Software Engineer")
	if j.Company != "Stealth" || j.Remote || j.Contract != ContractPJ || !slices.Contains(j.Tags, "Go") || !slices.Contains(j.Countries, "Brazil") {
		t.Fatalf("job: %+v", j)
	}
	if slices.Contains(j.Tags, "verificada") {
		t.Fatal("meta labels must not become tags")
	}
	j = jobs[1]
	if j.Company != "Coodesh" || j.Title != "Engenheiro de Software Backend Sênior (Híbrido, São Paulo)" {
		t.Fatalf("title split: %q / %q", j.Title, j.Company)
	}
}

func TestBackendBRLabels(t *testing.T) {
	var asked []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.URL.Query().Get("labels"))
		data, _ := os.ReadFile("testdata/backendbr.json")
		_, _ = w.Write(data)
	}))
	defer srv.Close()
	b := &BackendBR{Client: testClient(), BaseURL: srv.URL, Labels: []string{"Go", "Node.js"}}
	jobs, err := b.Fetch(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(asked, []string{"Go", "Node.js"}) {
		t.Fatalf("labels asked: %v", asked)
	}
	if len(jobs) != 3 {
		t.Fatalf("an issue under both labels must come once: %d jobs", len(jobs))
	}
}

func TestLangTerms(t *testing.T) {
	goT, nodeT := []string{"golang"}, []string{"nodejs"}
	cases := []struct {
		langs []string
		want  []string
	}{
		{nil, goT},
		{[]string{"go"}, goT},
		{[]string{"node"}, nodeT},
		{[]string{"go", "node"}, []string{"golang", "nodejs"}},
	}
	for _, c := range cases {
		if got := langTerms(c.langs, goT, nodeT); !slices.Equal(got, c.want) {
			t.Errorf("%v: %v, want %v", c.langs, got, c.want)
		}
	}
}

func TestHimalayas(t *testing.T) {
	srv := newFixtureServer(t, map[string]string{"/jobs/api/search": "himalayas.json"})
	jobs, err := (&Himalayas{Client: testClient(), BaseURL: srv.URL}).Fetch(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(jobs) != 3 || srv.hits.Load() != 1 {
		t.Fatalf("got %d jobs in %d calls; totalCount 3 means one page", len(jobs), srv.hits.Load())
	}
	j := find(t, jobs, "Golang Developer")
	if !j.Remote || !slices.Equal(j.Countries, []string{"United States"}) || j.Salary != "INR 600000-1500000 annual" {
		t.Fatalf("job: %+v", j)
	}
	if !slices.Contains(j.Tags, "Mid-level") {
		t.Fatalf("seniority should be a tag: %q", j.Tags)
	}
}

func TestRemoteOK(t *testing.T) {
	srv := newFixtureServer(t, map[string]string{"/api": "remoteok.json"})
	jobs, err := (&RemoteOK{Client: testClient(), BaseURL: srv.URL}).Fetch(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(jobs) != 3 {
		t.Fatalf("got %d jobs, the legal notice must be skipped", len(jobs))
	}
	j := jobs[0]
	if j.ExternalID != "1138532" || j.Company != "Maximum Technologies, Inc." || !j.Remote || len(j.Tags) != 0 {
		t.Fatalf("job: %+v", j)
	}
}

func TestWeWorkRemotely(t *testing.T) {
	srv := newFixtureServer(t, map[string]string{"/feed.rss": "wwr.rss"})
	jobs, err := (&WeWorkRemotely{Client: testClient(), URL: srv.URL + "/feed.rss"}).Fetch(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(jobs) != 3 {
		t.Fatalf("got %d jobs", len(jobs))
	}
	j := jobs[0]
	if j.Company != "Sezzle" || !strings.HasPrefix(j.Title, "Senior Payments Engineer") {
		t.Fatalf("company/title split: %q / %q", j.Company, j.Title)
	}
	if !slices.Equal(j.Countries, []string{"Anywhere in the World", "Mexico"}) {
		t.Fatalf("hints %q (the flag must be gone)", j.Countries)
	}
	if j.PostedAt.IsZero() || len(j.Raw) == 0 {
		t.Fatal("posted_at and raw must be set")
	}
}

type fakeCalls struct{ n int }

func (f *fakeCalls) CallsSince(context.Context, string, time.Time) (int, error) { return f.n, nil }

func TestRemotive(t *testing.T) {
	srv := newFixtureServer(t, map[string]string{"/api/remote-jobs": "remotive.json"})
	calls := &fakeCalls{n: RemotiveDailyLimit - 1}
	r := &Remotive{Client: testClient(), Calls: calls, BaseURL: srv.URL}
	jobs, err := r.Fetch(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(jobs) != 3 || jobs[0].ExternalID != "1185979" || jobs[0].Salary != "$50-$75 /hour" {
		t.Fatalf("jobs: %d %+v", len(jobs), jobs[0])
	}
	calls.n = RemotiveDailyLimit
	jobs, err = r.Fetch(context.Background())
	if !errors.Is(err, ErrQuota) || jobs != nil {
		t.Fatalf("at the limit the call must be skipped, got %d jobs, %v", len(jobs), err)
	}
	if srv.hits.Load() != 1 {
		t.Fatalf("the server saw %d calls, want 1", srv.hits.Load())
	}
}

func TestRateLimitIsReported(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "slow down", http.StatusTooManyRequests)
	}))
	defer srv.Close()
	_, err := (&RemoteOK{Client: testClient(), BaseURL: srv.URL}).Fetch(context.Background())
	if !errors.Is(err, ErrRateLimited) {
		t.Fatalf("want ErrRateLimited, got %v", err)
	}
}

func TestPolitenessDelay(t *testing.T) {
	srv := newFixtureServer(t, map[string]string{"/api": "remoteok.json"})
	c := &Client{HTTP: &http.Client{Timeout: 5 * time.Second}, Delay: 150 * time.Millisecond}
	start := time.Now()
	for range 3 {
		if _, _, err := c.Get(context.Background(), srv.URL+"/api", nil); err != nil {
			t.Fatal(err)
		}
	}
	if el := time.Since(start); el < 300*time.Millisecond {
		t.Fatalf("three calls to one host took %s, want at least two delays", el)
	}
}

func TestStripHTML(t *testing.T) {
	cases := []struct{ in, want string }{
		{"<p>Hello&nbsp;<b>world</b></p><ul><li>Go</li><li>SQL</li></ul>", "Hello world\n- Go\n- SQL"},
		{"&lt;h2&gt;Requisitos&lt;/h2&gt;&lt;p&gt;Go &amp;amp; gRPC&lt;/p&gt;", "Requisitos\nGo & gRPC"},
		{"<style>p{color:red}</style><script>x()</script>Text<br>More", "Text\nMore"},
		{"plain   text\n\n\n\nnext", "plain text\nnext"},
	}
	for _, tc := range cases {
		if got := StripHTML(tc.in); got != tc.want {
			t.Errorf("StripHTML(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestDetectContract(t *testing.T) {
	cases := []struct{ in, want string }{
		{"Contratação CLT com benefícios", ContractCLT},
		{"Modelo de contratação: PJ", ContractPJ},
		{"Contrato como pessoa jurídica", ContractPJ},
		{"CLT ou PJ, você escolhe", ""},
		{"We pay in USD", ""},
		{"Experience with clt tools", ""},
	}
	for _, tc := range cases {
		if got := DetectContract(tc.in); got != tc.want {
			t.Errorf("DetectContract(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestDetectRemote(t *testing.T) {
	cases := []struct {
		short []string
		desc  string
		want  bool
	}{
		{[]string{"Remote - Brazil"}, "", true},
		{[]string{"Remoto"}, "", true},
		{[]string{"São Paulo"}, "Modelo de trabalho: 100% remoto", true},
		{[]string{"São Paulo", "Hybrid"}, "fully remote team", false},
		{[]string{"Curitiba"}, "Trabalho presencial", false},
		{[]string{"Remote or hybrid"}, "", true},
	}
	for _, tc := range cases {
		if got := DetectRemote(tc.short, tc.desc); got != tc.want {
			t.Errorf("DetectRemote(%q, %q) = %v, want %v", tc.short, tc.desc, got, tc.want)
		}
	}
}

func TestLoadCompanies(t *testing.T) {
	c, err := LoadCompanies(filepath.Join("..", "..", "examples", "companies.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Greenhouse) == 0 || len(c.Lever) == 0 || len(c.Ashby) == 0 {
		t.Fatalf("example companies: %+v", c)
	}
	if c, err := LoadCompanies(filepath.Join(t.TempDir(), "none.yaml")); err != nil || len(c.Greenhouse) != 0 {
		t.Fatalf("missing file should be empty: %+v %v", c, err)
	}
}

func TestHimalayasPages(t *testing.T) {
	var pages []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Query().Get("page")
		pages = append(pages, p)
		_, _ = w.Write([]byte(`{"totalCount":3,"limit":2,"jobs":[{"title":"Go Dev ` + p + `","guid":"g` + p + `","applicationLink":"https://x/` + p + `"}]}`))
	}))
	defer srv.Close()
	jobs, err := (&Himalayas{Client: testClient(), BaseURL: srv.URL}).Fetch(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(pages, []string{"1", "2"}) || len(jobs) != 2 {
		t.Fatalf("pages %v, %d jobs; want pages 1 and 2", pages, len(jobs))
	}
}

func TestFixMojibake(t *testing.T) {
	cases := []struct{ in, want string }{
		{"Senior Engineer â\u0080\u0094 Kubernetes", "Senior Engineer — Kubernetes"},
		{"SÃ£o Paulo", "São Paulo"},
		{"São Paulo", "São Paulo"}, // already fine: Latin-1 bytes are not valid UTF-8
		{"Plain ASCII", "Plain ASCII"},
		{"Emoji 🚀 — dash", "Emoji 🚀 — dash"},
	}
	for _, tc := range cases {
		if got := fixMojibake(tc.in); got != tc.want {
			t.Errorf("fixMojibake(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestGupy(t *testing.T) {
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.EscapedPath())
		data, err := os.ReadFile(filepath.Join("testdata", "gupy-search.html"))
		if err != nil {
			t.Error(err)
		}
		_, _ = w.Write(data)
	}))
	t.Cleanup(srv.Close)
	g := &Gupy{Client: testClient(), BaseURL: srv.URL, Terms: []string{"golang", "go developer"}}
	jobs, err := g.Fetch(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	// Two terms return the same page: each job once, the portal-only link dropped.
	if len(jobs) != 2 {
		t.Fatalf("%d jobs, want 2: %+v", len(jobs), jobs)
	}
	j := find(t, jobs, "12869198 -PESSOA DESENVOLVEDORA PL Golang")
	if j.Source != "gupy" || j.ExternalID != "12869198" || j.Company != "Quality Digital" || !j.Remote ||
		j.ApplyURL != "https://qualitydigital.gupy.io/jobs/12869198" || j.PostedAt.IsZero() || j.Description == "" {
		t.Errorf("job: %+v", j)
	}
	if len(paths) != 2 || paths[1] != "/job-search/term=go%20developer&workplaceTypes%5B%5D=remote" && paths[1] != "/job-search/term=go%20developer&workplaceTypes[]=remote" {
		t.Errorf("paths: %q", paths)
	}
	if _, err := ParseGupySearch([]byte("<html>Just a moment...</html>")); err == nil {
		t.Error("a page without __NEXT_DATA__ must fail")
	}
	for in, want := range map[string]string{
		"https://acme.gupy.io/job/eyJqb2JJZCI6MX0=?jobBoardSource=gupy_portal": "https://acme.gupy.io/jobs/7",
		"https://portal.gupy.io/job/x":                                         "",
		"https://acme.gupy.io.evil.example/job/x":                              "",
	} {
		got, _ := GupyJobURL(in, 7)
		if got != want {
			t.Errorf("GupyJobURL(%s) = %q, want %q", in, got, want)
		}
	}
}

func TestGupyCareers(t *testing.T) {
	srv := newFixtureServer(t, map[string]string{
		"/acme/":         "gupy-careers.html",
		"/acme/jobs/101": "gupy-job.html",
	})
	g := &GupyCareers{Client: testClient(), Companies: []string{"acme"}, PageURL: srv.URL + "/%s"}
	jobs, err := g.Fetch(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	// Only the remote job with a technical title is opened and kept.
	if len(jobs) != 1 || srv.hits.Load() != 2 {
		t.Fatalf("%d jobs after %d requests, want 1 after 2: %+v", len(jobs), srv.hits.Load(), jobs)
	}
	j := jobs[0]
	if j.Source != "gupy" || j.ExternalID != "101" || j.Company != "Acme Pagamentos" || !j.Remote || !j.LocalCompany ||
		j.ApplyURL != "https://acme.gupy.io/jobs/101" || j.PostedAt.IsZero() ||
		!strings.Contains(j.Description, "Golang e PostgreSQL") || !strings.Contains(j.Description, "Construir APIs") ||
		!slices.Equal(j.Countries, []string{"Brazil"}) {
		t.Errorf("job: %+v", j)
	}
}

func TestInhireDetails(t *testing.T) {
	srv := newFixtureServer(t, map[string]string{
		"/job-posts/public/pages":                       "inhire-list.json",
		"/job-posts/public/pages/j1/careerPage/default": "inhire-job.json",
	})
	s := &Inhire{Client: testClient(), Companies: []string{"acme"}, BaseURL: srv.URL, Details: true}
	jobs, err := s.Fetch(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(jobs) != 1 {
		t.Fatalf("%d jobs, want 1: %+v", len(jobs), jobs)
	}
	j := jobs[0]
	if j.ExternalID != "acme/j1" || !j.Remote || !j.LocalCompany || j.Contract != ContractPJ ||
		!strings.Contains(j.Description, "Golang") || !slices.Equal(j.Countries, []string{"Brazil"}) || j.PostedAt.IsZero() {
		t.Errorf("job: %+v", j)
	}
	// Without Details every job comes back, titles only.
	srv.hits.Store(0)
	s.Details = false
	if jobs, err := s.Fetch(context.Background()); err != nil || len(jobs) != 3 || srv.hits.Load() != 1 {
		t.Fatalf("plain: %d jobs, %d requests, %v", len(jobs), srv.hits.Load(), err)
	}
}

func TestTechTitle(t *testing.T) {
	for title, want := range map[string]bool{
		"Pessoa Desenvolvedora Back-end Pleno": true,
		"SOFTWARE ENGINEER III":                true,
		"Engenheira de Dados":                  true,
		"Analista de Vendas":                   false,
		"Consultora de Cobrança Júnior":        false,
	} {
		if got := TechTitle(title); got != want {
			t.Errorf("TechTitle(%q) = %v, want %v", title, got, want)
		}
	}
}

func TestRemotar(t *testing.T) {
	srv := newFixtureServer(t, map[string]string{"/jobs": "remotar.json"})
	now := func() time.Time { return time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC) }
	r := &Remotar{Client: testClient(), BaseURL: srv.URL, Terms: []string{"golang", "go developer"}, Now: now}
	jobs, err := r.Fetch(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	// Two terms, one page each, the same jobs: each once, the expired one dropped.
	if len(jobs) != 2 || srv.hits.Load() != 2 {
		t.Fatalf("%d jobs after %d requests: %+v", len(jobs), srv.hits.Load(), jobs)
	}
	a := find(t, jobs, "Software Engineer Pleno")
	if a.Source != "remotar" || a.ExternalID != "174552" || a.Company != "Acme" || !a.Remote ||
		a.ApplyURL != "https://acme.inhire.app/vagas/abc/software-engineer" || !strings.Contains(a.Description, "Golang") ||
		!slices.Equal(a.Tags, []string{"Pleno"}) || a.PostedAt.IsZero() || a.Salary != "" {
		t.Errorf("inhire job: %+v", a)
	}
	b := find(t, jobs, "Desenvolvedor(a) Fullstack")
	if b.Remote || b.ApplyURL != "https://beta.gupy.io/jobs/12955657" || b.Salary != "BRL 8000 - 12000" {
		t.Errorf("gupy job: %+v", b)
	}
	// Postings older than MaxAge are dropped.
	r.MaxAge = 7 * 24 * time.Hour
	if jobs, err := r.Fetch(context.Background()); err != nil || len(jobs) != 1 || jobs[0].ExternalID != "174552" {
		t.Errorf("max age: %+v %v", jobs, err)
	}
}

func TestJobicy(t *testing.T) {
	srv := newFixtureServer(t, map[string]string{"/api/v2/remote-jobs": "jobicy.json"})
	s := &Jobicy{Client: testClient(), BaseURL: srv.URL}
	jobs, err := s.Fetch(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(jobs) != 1 {
		t.Fatalf("%d jobs: %+v", len(jobs), jobs)
	}
	j := jobs[0]
	if j.ExternalID != "154677" || j.Company != "Five" || !j.Remote || j.ApplyURL != "https://jobicy.com/jobs/154677-backend-go" ||
		!slices.Equal(j.Countries, []string{"LATAM", "Canada"}) || j.Salary != "USD 60000 - 80000 a year" || j.PostedAt.IsZero() {
		t.Errorf("job: %+v", j)
	}
}

func TestAllLeavesOffSourcesOut(t *testing.T) {
	names := func(cfg Config) []string {
		var out []string
		for _, s := range All(cfg) {
			out = append(out, s.Name())
		}
		return out
	}
	all := names(Config{})
	got := names(Config{Off: []string{"ashby", "remotive"}})
	if len(got) != len(all)-2 || slices.Contains(got, "ashby") || slices.Contains(got, "remotive") || !slices.Contains(got, "greenhouse") {
		t.Fatalf("sources: %v", got)
	}
}
