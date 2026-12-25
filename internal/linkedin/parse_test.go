package linkedin

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestJobID(t *testing.T) {
	cases := map[string]string{
		"https://www.linkedin.com/jobs/view/4497673110/":                                    "4497673110",
		"https://www.linkedin.com/jobs/view/4497673110/?trackingId=x&refId=y":               "4497673110",
		"https://www.linkedin.com/jobs/view/golang-engineer-at-acme-4497673110":             "4497673110",
		"https://br.linkedin.com/jobs/view/4497673110":                                      "4497673110",
		"https://www.linkedin.com/jobs/search-results/?currentJobId=4498824281&keywords=go": "4498824281",
		"https://www.linkedin.com/feed/":                                                    "",
	}
	for in, want := range cases {
		if got := JobID(in); got != want {
			t.Errorf("JobID(%q) = %q, want %q", in, got, want)
		}
	}
	if !IsJobURL("https://www.linkedin.com/jobs/view/4497673110/") || IsJobURL("https://jobs.lever.co/acme/123") ||
		IsJobURL("https://evil.example/linkedin.com/jobs/view/4497673110/") {
		t.Error("IsJobURL")
	}
}

func TestExternalTarget(t *testing.T) {
	cases := map[string]string{
		"https://www.linkedin.com/safety/go/?url=https%3A%2F%2Fcarreiras%2Eifood%2Ecom%2Ebr%2Fjob%2F8693389002%2F&urlhash=x&isSdui=true": "https://carreiras.ifood.com.br/job/8693389002/",
		"/redir/redirect?url=https%3A%2F%2Fjobs.lever.co%2Facme%2F1":                                                                     "https://jobs.lever.co/acme/1",
		"https://job-boards.greenhouse.io/acme/jobs/1":                                                                                   "https://job-boards.greenhouse.io/acme/jobs/1",
		"https://www.linkedin.com/jobs/view/1234567/":                                                                                    "",
		"https://www.linkedin.com/safety/go/?url=javascript%3Aalert":                                                                     "",
		"#": "",
		"":  "",
	}
	for in, want := range cases {
		if got := ExternalTarget(in); got != want {
			t.Errorf("ExternalTarget(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestParsePosted(t *testing.T) {
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	cases := map[string]time.Duration{
		"há 4 dias":               4 * 24 * time.Hour,
		"Compartilhada há 2 dias": 2 * 24 * time.Hour,
		"Anunciada há 7 horas":    7 * time.Hour,
		"há 1 semana":             7 * 24 * time.Hour,
		"há um mês":               30 * 24 * time.Hour,
		"há 30 minutos":           30 * time.Minute,
		"Reposted 3 days ago":     3 * 24 * time.Hour,
		"2 weeks ago":             14 * 24 * time.Hour,
		"a month ago":             30 * 24 * time.Hour,
		"hace 5 días":             5 * 24 * time.Hour,
	}
	for in, d := range cases {
		got, ok := ParsePosted(in, now)
		if !ok || !got.Equal(now.Add(-d)) {
			t.Errorf("ParsePosted(%q) = %v, %v; want %v", in, got, ok, now.Add(-d))
		}
	}
	if _, ok := ParsePosted("Brasil", now); ok {
		t.Error("a place is not a date")
	}
}

func TestParseApplicants(t *testing.T) {
	cases := []struct {
		in   string
		n    int
		over bool
	}{
		{"62 candidaturas", 62, false},
		{"Mais de 100 pessoas clicaram em Candidate-se", 100, true},
		{"12 pessoas clicaram em Candidate-se", 12, false},
		{"Over 200 applicants", 200, true},
		{"1.234 candidatos", 1234, false},
	}
	for _, c := range cases {
		n, over, ok := ParseApplicants(c.in)
		if !ok || n != c.n || over != c.over {
			t.Errorf("ParseApplicants(%q) = %d %v %v", c.in, n, over, ok)
		}
	}
}

func TestWorkplace(t *testing.T) {
	cases := map[string]string{
		"Remoto": WorkplaceRemote, "Remote": WorkplaceRemote, "Brasil (Remoto)": WorkplaceRemote,
		"Híbrido": WorkplaceHybrid, "São Paulo, SP (Híbrido)": WorkplaceHybrid, "Presencial": WorkplaceOnSite,
		"On-site": WorkplaceOnSite, "Tempo integral": "", "Remote work with Go": "",
	}
	for in, want := range cases {
		if got := Workplace(in); got != want {
			t.Errorf("Workplace(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestNormalize(t *testing.T) {
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	ext := Detail{
		URL:         "https://www.linkedin.com/jobs/search-results/?currentJobId=4498824281&keywords=golang",
		DocTitle:    "Backend Developer Go | Acme | LinkedIn",
		JobID:       "4498824281",
		Company:     "Acme",
		Title:       "Backend Developer Go",
		Meta:        []string{"Curitiba, Paraná, Brasil", "há 1 dia", "12 pessoas clicaram em Candidate-se"},
		Chips:       []string{"Acme", "Remoto", "Tempo integral", "Candidatar-se", "Salvar"},
		ApplyLabel:  "Candidatar-se no site da empresa",
		ApplyText:   "Candidatar-se",
		ApplyHref:   "https://www.linkedin.com/safety/go/?url=https%3A%2F%2Fjobs.lever.co%2Facme%2Fabc%3Futm_source%3DLinkedIn&urlhash=x",
		Description: "Go, Kafka, PostgreSQL. Contrato PJ.",
		HasTopCard:  true,
	}
	p := Normalize(ext, Card{ID: "4498824281"}, now)
	if p.ID != "4498824281" || p.Title != "Backend Developer Go" || p.Company != "Acme" || p.Location != "Curitiba, Paraná, Brasil" ||
		p.Workplace != WorkplaceRemote || p.EasyApply || p.ExternalURL != "https://jobs.lever.co/acme/abc?utm_source=LinkedIn" ||
		p.Applicants != 12 || !p.PostedAt.Equal(now.Add(-24*time.Hour)) || p.Channel() != "external" {
		t.Fatalf("external posting: %+v", p)
	}
	j := p.Job()
	if j.Source != SourceName || j.ExternalID != p.ID || j.ApplyURL != p.ExternalURL || !j.Remote || j.Contract != "pj" ||
		len(j.Countries) != 1 || j.Countries[0] != p.Location {
		t.Fatalf("external job: %+v", j)
	}
	back, ok := RawPosting(j.Raw)
	if !ok || back.ExternalURL != p.ExternalURL || back.URL != ViewURL(p.ID) {
		t.Fatalf("raw posting: %+v %v", back, ok)
	}

	// Easy Apply, with the title only in the document title and the place
	// only in the card.
	ea := Detail{DocTitle: "Golang Engineer - Remote Work | INDI Staffing | LinkedIn", JobID: "4497673110",
		Meta: []string{"", "há 4 dias", "62 candidaturas"}, ApplyLabel: "Usar a candidatura simplificada para esta vaga", HasTopCard: true}
	card := Card{ID: "4497673110", Lines: []string{"Golang Engineer - Remote Work", "INDI Staffing", "Brasil (Remoto)", "há 4 dias · Candidatura simplificada"}}
	p = Normalize(ea, card, now)
	if p.Title != "Golang Engineer - Remote Work" || p.Company != "INDI Staffing" || p.Location != "Brasil" ||
		p.Workplace != WorkplaceRemote || !p.EasyApply || p.Applicants != 62 || p.Channel() != "easy_apply" {
		t.Fatalf("easy apply posting: %+v", p)
	}
	if j := p.Job(); j.ApplyURL != "https://www.linkedin.com/jobs/view/4497673110/" {
		t.Fatalf("easy apply job applies on LinkedIn: %s", j.ApplyURL)
	}

	done := Normalize(Detail{JobID: "1234567", Title: "X", Company: "Y", AlreadyText: "Candidatura enviada há 3 dias",
		ApplyLabel: ""}, Card{}, now)
	if !done.AlreadyApplied {
		t.Fatal("already applied not seen")
	}
	closed := Normalize(Detail{JobID: "1234567", Title: "X", Company: "Y", ClosedText: "No longer accepting applications"}, Card{}, now)
	if !closed.Closed {
		t.Fatal("closed posting not seen")
	}
}

func TestSearchURL(t *testing.T) {
	s := Defaults()
	u := SearchURL(s, "backend go", 0)
	for _, want := range []string{"keywords=backend+go", "geoId=" + BrazilGeoID, "f_WT=2", "f_TPR=r604800", "location=Brazil"} {
		if !strings.Contains(u, want) {
			t.Errorf("%s lacks %s", u, want)
		}
	}
	if strings.Contains(u, "start=") {
		t.Errorf("first page with start: %s", u)
	}
	if u := SearchURL(s, "golang", 2); !strings.Contains(u, "start=50") {
		t.Errorf("page 3: %s", u)
	}
	if strings.Contains(u, "f_AL") {
		t.Errorf("plain search with the Easy Apply filter: %s", u)
	}
	if u := SearchURL(s.WithEasyApply(), "golang", 0); !strings.Contains(u, "f_AL=true") {
		t.Errorf("Easy Apply pass: %s", u)
	}
	if got := s.WithEasyApply().Queries; len(got) != len(s.Queries) {
		t.Errorf("Easy Apply pass searches %v, want every query", got)
	}
	s.EasyApplyQueries = []string{"golang"}
	if got := s.WithEasyApply().Queries; len(got) != 1 || got[0] != "golang" || len(s.Queries) < 2 {
		t.Errorf("Easy Apply pass searches %v, plain one %v", got, s.Queries)
	}
	if s.MaxPages = 3; s.WithEasyApply().MaxPages != 1 {
		t.Errorf("Easy Apply pass reads %d pages, want 1", s.WithEasyApply().MaxPages)
	}
	// The second pass searches the region of Latin America.
	places := s.Places()
	if len(places) != 2 || places[0].GeoID != BrazilGeoID || places[1].GeoID != LatinAmericaGeoID || places[1].Location != "Latin America" {
		t.Fatalf("places: %+v", places)
	}
	u = SearchURL(s.At(places[1]), "golang", 0)
	if !strings.Contains(u, "geoId="+LatinAmericaGeoID) || !strings.Contains(u, "location=Latin+America") || !strings.Contains(u, "f_WT=2") {
		t.Errorf("Latin America pass: %s", u)
	}
}

func TestLoadSettings(t *testing.T) {
	dir := t.TempDir()
	s, err := LoadSettings(filepath.Join(dir, "settings.yaml"))
	if err != nil || !s.Enabled || len(s.Queries) != len(DefaultQueries) || s.MaxPages != 2 || s.PageDelayS.Min != 3 {
		t.Fatalf("defaults: %+v %v", s, err)
	}
	path := filepath.Join(dir, "settings.yaml")
	if err := os.WriteFile(path, []byte("levels: [mid]\nlinkedin:\n  queries: [golang]\n  max_pages: 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err = LoadSettings(path)
	if err != nil || len(s.Queries) != 1 || s.MaxPages != 1 || s.GeoID != BrazilGeoID || !s.RemoteOnly {
		t.Fatalf("override: %+v %v", s, err)
	}
	if err := os.WriteFile(path, []byte("linkedin:\n  max_pages: 0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadSettings(path); err == nil {
		t.Fatal("max_pages 0 accepted")
	}
}
