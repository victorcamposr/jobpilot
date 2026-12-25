package match

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/victorcamposr/jobpilot/internal/profile"
	"github.com/victorcamposr/jobpilot/internal/source"
)

func TestHasGo(t *testing.T) {
	cases := []struct {
		name string
		job  source.Job
		want bool
	}{
		// English
		{"golang in text", source.Job{Description: "We use golang for everything."}, true},
		{"Go in title", source.Job{Title: "Backend Engineer (Go)"}, true},
		{"Go developer title", source.Job{Title: "Senior Go Developer"}, true},
		{"experience with Go", source.Job{Description: "Strong experience with Go and PostgreSQL."}, true},
		{"language list", source.Job{Description: "You know Python, Go or Rust."}, true},
		{"skills bullet", source.Job{Description: "Requirements\n- Go\n- Kafka"}, true},
		{"Go-based", source.Job{Description: "Our Go-based services handle payments."}, true},
		{"Go is our language", source.Job{Description: "Go is our main language."}, true},
		{"skill tag", source.Job{Title: "Backend Engineer", Tags: []string{"Go", "AWS"}}, true},
		{"go-to-market", source.Job{Title: "Go-to-market Manager", Description: "Own our Go-to-market strategy."}, false},
		{"go above and beyond", source.Job{Description: "People who go above and beyond for customers."}, false},
		{"sentence-start verb", source.Job{Description: "Go beyond: as an engineer you will build APIs."}, false},
		{"let's go", source.Job{Description: "Ready? Let's Go! Join our engineering team."}, false},
		{"go live", source.Job{Description: "Help customers Go live faster."}, false},
		{"lowercase go near tech", source.Job{Description: "Engineers go to production with Python daily."}, false},
		{"Django not Go", source.Job{Description: "Django and Flask experience."}, false},
		// Portuguese
		{"desenvolvedor golang", source.Job{Title: "Desenvolvedor(a) Golang Pleno"}, true},
		{"experiencia em Go", source.Job{Description: "Experiência sólida em Go e microsserviços."}, true},
		{"conhecimento em Go", source.Job{Description: "Desejável conhecimento em Go."}, true},
		{"shouted title", source.Job{Title: "SOFTWARE ENGINEER GO PLENO"}, true},
		{"bora", source.Job{Description: "Bora? Go go go! Venha fazer parte do time."}, false},
		{"pt verb go", source.Job{Description: "Somos uma empresa go-to-market focada em vendas."}, false},
		{"GO in normal text", source.Job{Description: "Vagas para o estado de GO e região."}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ev := HasGo(tc.job)
			if got != tc.want {
				t.Fatalf("HasGo = %v (%q), want %v", got, ev, tc.want)
			}
		})
	}
}

func TestLevel(t *testing.T) {
	def := DefaultLevels
	all := []Level{LevelJunior, LevelMid, LevelSenior, LevelUnspecified}
	cases := []struct {
		title   string
		tags    []string
		allowed []Level
		want    bool
	}{
		{"Senior Backend Engineer", nil, def, false},
		{"Senior Backend Engineer", nil, []Level{LevelMid, LevelSenior}, true},
		{"Sr. Go Developer", nil, def, false},
		{"Engenheiro de Software Sênior", nil, def, false},
		{"Desenvolvedor Go Pleno", nil, def, true},
		{"Mid-level Backend Engineer", nil, def, true},
		{"Software Engineer II", nil, def, true},
		{"SOFTWARE ENGINEER GO PL", nil, []Level{LevelMid}, true},
		{"Go Developer with PL/SQL", nil, []Level{LevelMid}, false},
		{"Software Engineer III", nil, def, false},
		{"Software Engineer I", nil, def, false},
		{"Software Engineer I", nil, all, true},
		{"Software Engineer", nil, def, true},
		{"Software Engineer", nil, []Level{LevelMid}, false},
		{"Pleno/Sênior Go Developer", nil, def, true},
		{"Semi-senior Backend Developer", nil, def, true},
		{"Junior/Pleno Go Developer", nil, def, true},
		{"Junior Go Developer", nil, def, false},
		{"Junior Go Developer", nil, all, true},
		{"Desenvolvedor Júnior", nil, def, false},
		{"Estágio em Desenvolvimento", nil, all, false},
		{"Software Engineering Intern", nil, all, false},
		{"Staff Engineer", nil, all, false},
		{"Principal Software Engineer", nil, all, false},
		{"Tech Lead Go", nil, all, false},
		{"Engineering Manager", nil, all, false},
		{"Backend Developer", []string{"Júnior"}, def, false},
		{"Backend Developer", []string{"Júnior", "Pleno"}, def, true},
		{"Backend Developer", []string{"Entry-level"}, def, false},
		{"Backend Developer", []string{"Mid-level"}, def, true},
		{"Backend Developer", []string{"Golang Developer", "Senior"}, def, false},
		{"Backend Developer", []string{"Golang Developer", "Senior"}, all, true},
		{"Backend Developer", []string{"Executive"}, all, false},
		{"Backend Developer", []string{"Golang Developer"}, def, true},
		// The title wins over the tags.
		{"Desenvolvedor Pleno", []string{"Sênior"}, def, true},
	}
	for _, tc := range cases {
		got, reason := levelOK(source.Job{Title: tc.title, Tags: tc.tags}, tc.allowed)
		if got != tc.want {
			t.Errorf("levelOK(%q, %q, %v) = %v (%s), want %v", tc.title, tc.tags, tc.allowed, got, reason, tc.want)
		}
	}
	if _, reason := levelOK(source.Job{Title: "Senior Go Engineer"}, def); reason != "level: senior" {
		t.Errorf("reason %q", reason)
	}
}

func TestParseLevels(t *testing.T) {
	if l, err := ParseLevels(nil); err != nil || len(l) != 2 || l[0] != LevelMid || l[1] != LevelUnspecified {
		t.Errorf("default: %v %v", l, err)
	}
	if l, err := ParseLevels([]string{"Senior", " mid "}); err != nil || len(l) != 2 || l[0] != LevelSenior {
		t.Errorf("parse: %v %v", l, err)
	}
	if _, err := ParseLevels([]string{"pleno"}); err == nil {
		t.Error("unknown level accepted")
	}
}

func TestRegion(t *testing.T) {
	cases := []struct {
		name          string
		job           source.Job
		international bool
		want          bool
		note          bool
	}{
		{"brazil", source.Job{Countries: []string{"Remote", "Brazil"}}, false, true, false},
		{"são paulo", source.Job{Countries: []string{"São Paulo"}}, false, true, false},
		{"latam", source.Job{Countries: []string{"LATAM"}}, false, true, false},
		{"one latam country", source.Job{Countries: []string{"Buenos Aires", "AR"}}, false, false, false},
		{"latam country in portuguese", source.Job{Countries: []string{"Cidade do México e Região"}}, false, false, false},
		{"latam country in the title", source.Job{Title: "Backend Engineer – Colombia, Peru & Chile", Countries: []string{"CO"}}, false, false, false},
		{"latam title wins over a city", source.Job{Title: "Junior Engineer (LATAM)", Countries: []string{"Bogotá, Colômbia"}}, false, true, false},
		{"brazil title", source.Job{Title: "Junior Engineer (Brazil)", Countries: []string{"Remote"}}, false, true, false},
		{"anywhere", source.Job{Countries: []string{"Anywhere in the World"}}, false, true, false},
		{"us only", source.Job{Countries: []string{"United States"}}, false, false, false},
		{"colorado is not colombia", source.Job{Countries: []string{"Denver", "CO"}}, false, false, false},
		{"eu list", source.Job{Countries: []string{"Germany", "Poland"}}, false, false, false},
		{"us and brazil", source.Job{Countries: []string{"United States", "Brazil"}}, false, true, false},
		{"international accepts all", source.Job{Countries: []string{"Germany"}}, true, true, false},
		{"local company, no hint", source.Job{Countries: []string{"Remoto"}, LocalCompany: true}, false, true, false},
		{"description us only", source.Job{Description: "This role is US-only."}, false, false, false},
		{"description work auth", source.Job{Description: "You must be authorized to work in the United States."}, false, false, false},
		{"description latam", source.Job{Description: "We hire across Latin America."}, false, true, false},
		{"unknown", source.Job{Description: "A great team."}, false, true, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ok, reason, note := regionOK(tc.job, tc.international)
			if ok != tc.want || (note != "") != tc.note {
				t.Fatalf("regionOK = %v %q %q, want %v note %v", ok, reason, note, tc.want, tc.note)
			}
		})
	}
}

func testMatcher(t *testing.T) *Matcher {
	t.Helper()
	p := &profile.Profile{Name: "T", Skills: []profile.Skill{
		{Name: "Go", Aliases: []string{"Golang"}, Evidence: profile.EvidenceWork},
		{Name: "PostgreSQL", Aliases: []string{"Postgres"}, Evidence: profile.EvidenceWork},
		{Name: "gRPC", Evidence: profile.EvidenceProject},
		{Name: "Kafka", Evidence: profile.EvidenceStudying},
		{Name: "Hexagonal", Evidence: profile.EvidenceWork}, // not in the dictionary
	}}
	return New(p, &profile.Answers{Contracts: []string{"pj"}})
}

func hit(r Result, term string) (Hit, bool) {
	for _, h := range r.Hits {
		if h.Term == term {
			return h, true
		}
	}
	return Hit{}, false
}

func TestEvaluate(t *testing.T) {
	m := testMatcher(t)
	desc := strings.Join([]string{
		"Sobre nós",
		"Somos uma fintech. Usamos Hexagonal no dia a dia.",
		"Requisitos",
		"- Experiência com Go",
		"- PostgreSQL e Kafka",
		"- AWS",
		"Diferenciais",
		"- gRPC",
		"- Terraform",
		"Benefícios",
		"- Plano de saúde",
	}, "\n")
	j := source.Job{Title: "Desenvolvedor Go Pleno", Remote: true, Countries: []string{"Brasil"}, Description: desc, Contract: "clt"}
	r := m.Evaluate(j)
	if !r.Passed {
		t.Fatalf("should pass: %+v", r)
	}
	checks := []struct {
		term, section string
		credit        float64
	}{
		{"Go", SectionTitle, 1.0},
		{"PostgreSQL", SectionRequired, 1.0},
		{"Kafka", SectionRequired, 0.25},
		{"AWS", SectionRequired, 0},
		{"gRPC", SectionNice, 0.4 * 0.7},
		{"Terraform", SectionNice, 0},
		{"Hexagonal", SectionOther, 0.6},
	}
	for _, c := range checks {
		h, ok := hit(r, c.term)
		if !ok || h.Section != c.section || abs(h.Credit-c.credit) > 1e-9 {
			t.Errorf("%s: hit %+v (found %v), want section %s credit %.2f", c.term, h, ok, c.section, c.credit)
		}
	}
	if gaps := r.GapTerms(); !slices.Equal(gaps, []string{"AWS", "Terraform"}) {
		t.Errorf("gaps %v, want AWS (required) then Terraform (nice)", gaps)
	}
	// credit 1+1+0.25+0+0.28+0+0.6 = 3.13 over weights 1+1+1+1+0.4+0.4+0.6 = 5.4
	// = 58, and Go in the title takes it 35% of the way to 100.
	if r.Score != 73 {
		t.Errorf("score %d, want 73", r.Score)
	}
	if !slices.Contains(r.Notes, "contract clt not in answers") {
		t.Errorf("notes %v", r.Notes)
	}
}

// A job that names one or two technologies the profile has cannot score
// 100: the sample is too small to say much about the fit.
func TestScoreDamping(t *testing.T) {
	m := testMatcher(t)
	cases := []struct {
		desc string
		max  int
	}{
		{"Requisitos\n- Experiência com Go", 63},
		{"Requisitos\n- Experiência com Go\n- PostgreSQL", 70},
	}
	for _, c := range cases {
		r := m.Evaluate(source.Job{Title: "Backend", Remote: true, Description: c.desc})
		if r.Score > c.max || r.Score < c.max-1 {
			t.Errorf("%q: score %d with %d hits, want %d", c.desc, r.Score, len(r.Hits), c.max)
		}
	}
	if d := damping(6); d != 1 {
		t.Errorf("six terms should count in full, got %v", d)
	}
}

func TestEvaluateRejects(t *testing.T) {
	m := testMatcher(t)
	base := source.Job{Title: "Go Developer", Remote: true, Countries: []string{"Brazil"}, Description: "Go and Postgres"}
	cases := []struct {
		name   string
		mutate func(*source.Job)
		reason string
	}{
		{"on site", func(j *source.Job) { j.Remote = false }, "not remote"},
		{"no go", func(j *source.Job) { j.Title = "Python Developer"; j.Description = "Django" }, "no Go"},
		{"region", func(j *source.Job) { j.Countries = []string{"United States"} }, "region: United States"},
		{"level", func(j *source.Job) { j.Title = "Staff Go Developer" }, "level: staff"},
		{"pcd", func(j *source.Job) { j.Title = "Go Developer (Afirmativa para Pessoas com Deficiência)" }, "reserved for people with disabilities"},
		{"ai trainer", func(j *source.Job) { j.Title = "Coding Expert, AI Trainer" }, "gig or AI-training task, not a developer job"},
		{"hourly gig", func(j *source.Job) { j.Title = "Cybersecurity Expert | $25/hr Remote" }, "gig or AI-training task, not a developer job"},
		{"pcd short", func(j *source.Job) { j.Title = "Vaga exclusiva PcD - Go Developer" }, "reserved for people with disabilities"},
	}
	for _, tc := range cases {
		j := base
		tc.mutate(&j)
		r := m.Evaluate(j)
		if r.Passed || r.Reason != tc.reason {
			t.Errorf("%s: passed %v reason %q, want %q", tc.name, r.Passed, r.Reason, tc.reason)
		}
	}
}

func TestNoRequirementsHeading(t *testing.T) {
	m := testMatcher(t)
	r := m.Evaluate(source.Job{Title: "Backend", Remote: true, Description: "We use Golang, Postgres and Kafka. Experience with RabbitMQ is a plus."})
	if h, _ := hit(r, "PostgreSQL"); h.Weight != 1.0 {
		t.Errorf("without headings plain text counts as required: %+v", h)
	}
	if h, _ := hit(r, "RabbitMQ"); h.Section != SectionNice {
		t.Errorf("inline 'is a plus' should be nice: %+v", h)
	}
}

func TestTechTerms(t *testing.T) {
	cases := []struct {
		name, text string
		want       bool
	}{
		{"Helm", "Deploy with Helm charts", true},
		{"Helm", "Take the helm of the team", false},
		{"REST", "Build REST APIs", true},
		{"REST", "the rest of the team", false},
		{"Java", "JavaScript and React", false},
		{"Java", "Java 21", true},
		{"SQL", "PostgreSQL only", false},
		{"Node.js", "Node.js services", true},
		{"C#", "C# and .NET", true},
		{"C++", "Modern C++", true},
		{"CI/CD", "pipelines de CI/CD", true},
		{"Microservices", "arquitetura de microsserviços", true},
		{"Kubernetes", "k8s clusters", true},
		{"SQS", "filas com SQS e SNS", true},
		{"Event-driven", "arquitetura orientada a eventos", true},
		{"Unit testing", "Criar e evoluir testes automatizados", true},
		{"Integration testing", "Criar e evoluir testes automatizados", true},
		{"Integration testing", "write automated tests", true},
		{"Unit testing", "a unit of testing time", false},
		{"Code review", "Participar de code reviews e discussões técnicas", true},
		{"Code review", "faz revisão de código", true},
		{"Code review", "code reviewer", false},
	}
	byName := map[string]Tech{}
	for _, d := range TechDict {
		byName[d.Name] = d
	}
	for _, tc := range cases {
		d, ok := byName[tc.name]
		if !ok {
			t.Fatalf("%s not in TechDict", tc.name)
		}
		if got := newTerm(d.Name, d.Aliases, d.CaseSensitive).in(tc.text); got != tc.want {
			t.Errorf("%s in %q = %v, want %v", tc.name, tc.text, got, tc.want)
		}
	}
}

// The parsed fixtures of the source package go through the matcher: the
// Stone Go jobs pass, the account executive does not.
func TestFixtureJobs(t *testing.T) {
	p, a, err := profile.Load(filepath.Join("..", "..", "examples"))
	if err != nil {
		t.Fatal(err)
	}
	m := New(p, a)
	jobs := []source.Job{
		{Title: "SOFTWARE ENGINEER GO PLENO", Remote: true, Countries: []string{"Remoto"}, LocalCompany: true,
			Description: "Requisitos\n- Experiência com Go\n- Kafka e PostgreSQL"},
		{Title: "Account Executive", Remote: false, Countries: []string{"Sao Paulo", "Brasil"}, LocalCompany: true, Description: "Vendas"},
	}
	if r := m.Evaluate(jobs[0]); !r.Passed || r.Score == 0 {
		t.Fatalf("go job: %+v", r)
	}
	if r := m.Evaluate(jobs[1]); r.Passed {
		t.Fatalf("sales job passed: %+v", r)
	}
}

func abs(f float64) float64 {
	if f < 0 {
		return -f
	}
	return f
}

func TestLoadLevels(t *testing.T) {
	dir := t.TempDir()
	if l, err := LoadLevels(filepath.Join(dir, "missing.yaml")); err != nil || len(l) != 2 {
		t.Fatalf("missing file: %v %v", l, err)
	}
	path := filepath.Join(dir, "settings.yaml")
	if err := os.WriteFile(path, []byte("llm:\n  model: sonnet\nlevels: [mid, senior]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if l, err := LoadLevels(path); err != nil || len(l) != 2 || l[1] != LevelSenior {
		t.Fatalf("levels: %v %v", l, err)
	}
	if err := os.WriteFile(path, []byte("levels: [lead]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadLevels(path); err == nil {
		t.Fatal("bad level accepted")
	}
}

func TestIsJunior(t *testing.T) {
	cases := []struct {
		job  source.Job
		want bool
	}{
		{source.Job{Title: "Desenvolvedor Back-end Júnior"}, true},
		{source.Job{Title: "Junior/Pleno Go Developer"}, true},
		{source.Job{Title: "Go Developer", Tags: []string{"Júnior"}}, true},
		{source.Job{Title: "Go Developer", Description: "Senioridade: Júnior. APIs in Go."}, true},
		{source.Job{Title: "Go Developer Pleno", Description: "Senioridade: Júnior"}, false},
		{source.Job{Title: "Go Developer", Description: "You will mentor junior engineers."}, false},
		{source.Job{Title: "Go Developer"}, false},
	}
	for _, c := range cases {
		if got := IsJunior(c.job); got != c.want {
			t.Errorf("%q %v %q: got %v", c.job.Title, c.job.Tags, c.job.Description, got)
		}
	}
}
