package match

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/victorcamposr/jobpilot/internal/source"
)

func TestHasNode(t *testing.T) {
	cases := []struct {
		name string
		job  source.Job
		want bool
	}{
		{"Node.js in title", source.Job{Title: "Desenvolvedor Node.js Pleno"}, true},
		{"NodeJS", source.Job{Description: "Experiência com NodeJS e PostgreSQL."}, true},
		{"Node JS", source.Job{Description: "Stack: Node JS, React"}, true},
		{"lowercase node.js", source.Job{Description: "we run node.js on AWS"}, true},
		{"NestJS", source.Job{Description: "APIs em NestJS"}, true},
		{"Node with context", source.Job{Description: "Backend developer with strong Node and TypeScript."}, true},
		{"em Node", source.Job{Description: "Sólida experiência em Node."}, true},
		{"Node on a list", source.Job{Description: "Requisitos\n- Node\n- MongoDB"}, true},
		{"skill tag", source.Job{Title: "Backend Engineer", Tags: []string{"Node", "AWS"}}, true},
		{"Node tag with dot", source.Job{Title: "Backend Engineer", Tags: []string{"Node.js"}}, true},
		{"cluster node", source.Job{Description: "Each cluster node runs a Go agent."}, false},
		{"Kubernetes Node", source.Job{Description: "Manage Kubernetes Node pools with Terraform."}, false},
		{"kubernetes nodes", source.Job{Description: "Operate kubernetes nodes and services."}, false},
		{"graph Node", source.Job{Description: "Every Node of the graph is a service."}, false},
		{"Go only", source.Job{Title: "Go Developer", Description: "Golang e Postgres"}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ev := HasNode(tc.job)
			if got != tc.want {
				t.Fatalf("HasNode = %v (%q), want %v", got, ev, tc.want)
			}
		})
	}
}

func TestParseLanguages(t *testing.T) {
	if l, err := ParseLanguages(nil); err != nil || !slices.Equal(l, []Language{LanguageGo}) {
		t.Fatalf("default: %v %v", l, err)
	}
	if l, err := ParseLanguages([]string{"Go", " node ", "go"}); err != nil || !slices.Equal(l, []Language{LanguageGo, LanguageNode}) {
		t.Fatalf("go, node: %v %v", l, err)
	}
	if _, err := ParseLanguages([]string{"python"}); err == nil {
		t.Fatal("python accepted")
	}
}

func TestEvaluateLanguages(t *testing.T) {
	goJob := source.Job{Title: "Go Developer", Remote: true, Countries: []string{"Brazil"}, Description: "Golang e Postgres"}
	nodeJob := source.Job{Title: "Desenvolvedor Node.js", Remote: true, Countries: []string{"Brazil"}, Description: "NestJS e Postgres"}
	pyJob := source.Job{Title: "Python Developer", Remote: true, Countries: []string{"Brazil"}, Description: "Django"}
	cases := []struct {
		name   string
		langs  []Language
		job    source.Job
		passed bool
		lang   Language
		reason string
	}{
		{"default takes Go", nil, goJob, true, LanguageGo, ""},
		{"default drops Node", nil, nodeJob, false, "", "no Go"},
		{"default drops Python", nil, pyJob, false, "", "no Go"},
		{"both take Go", []Language{LanguageGo, LanguageNode}, goJob, true, LanguageGo, ""},
		{"both take Node", []Language{LanguageGo, LanguageNode}, nodeJob, true, LanguageNode, ""},
		{"both drop Python", []Language{LanguageGo, LanguageNode}, pyJob, false, "", "no Go or Node.js"},
		{"node only drops Go", []Language{LanguageNode}, goJob, false, "", "no Node.js"},
	}
	for _, tc := range cases {
		m := testMatcher(t)
		m.SetLanguages(tc.langs)
		r := m.Evaluate(tc.job)
		if r.Passed != tc.passed || r.Language != tc.lang || r.Reason != tc.reason {
			t.Errorf("%s: passed %v language %q reason %q", tc.name, r.Passed, r.Language, r.Reason)
		}
	}
	m := testMatcher(t)
	m.SetLanguages([]Language{LanguageGo, LanguageNode})
	if r := m.Evaluate(nodeJob); r.NodeEvidence == "" || r.GoEvidence != "" {
		t.Errorf("evidence: go %q node %q", r.GoEvidence, r.NodeEvidence)
	}
}

// ptJob is a Portuguese description, long enough for the language check.
const ptJob = `Sobre a vaga
Somos uma empresa de tecnologia que cresce rápido e buscamos uma pessoa para o nosso time de backend.
Você vai trabalhar com a gente na construção de APIs em Go, com foco em qualidade e performance.

Requisitos
- Experiência com Go e PostgreSQL
- Conhecimento em Docker e Kubernetes
- Vivência com mensageria (Kafka ou RabbitMQ)
`

// enJob is an English description with no explicit English requirement.
const enJob = `About the role
We are a fast-growing fintech and we are looking for a backend engineer to join our platform team.
You will design and build the services that move money for our customers, and you will work with
product and design to ship features that matter.

Requirements
- 3+ years of experience with Go in production
- Experience with PostgreSQL and Kafka
- You care about testing and code review
`

func TestAsksEnglish(t *testing.T) {
	cases := []struct {
		name string
		job  source.Job
		want bool
	}{
		{"pt with English title", source.Job{Title: "Backend Software Engineer (Go)", Description: ptJob}, false},
		{"English description", source.Job{Title: "Backend Engineer", Description: enJob}, true},
		{"inglês técnico", source.Job{Description: ptJob + "- Inglês técnico\n"}, false},
		{"leitura em inglês", source.Job{Description: ptJob + "- Leitura em inglês\n"}, false},
		{"inglês para leitura", source.Job{Description: ptJob + "- Inglês intermediário para leitura de documentação\n"}, false},
		{"inglês avançado", source.Job{Description: ptJob + "- Inglês avançado\n"}, true},
		{"inglês fluente", source.Job{Description: ptJob + "- Inglês fluente para reuniões com o time global\n"}, true},
		{"fluência em inglês", source.Job{Description: ptJob + "- Fluência em inglês\n"}, true},
		{"intermediário/avançado", source.Job{Description: ptJob + "- Inglês intermediário/avançado\n"}, true},
		{"conversação", source.Job{Description: ptJob + "- Conversação em inglês\n"}, true},
		{"inglês B2", source.Job{Description: ptJob + "- Inglês (B2 ou superior)\n"}, true},
		{"English C1", source.Job{Description: ptJob + "- English (C1)\n"}, true},
		{"advanced English", source.Job{Description: ptJob + "- Advanced English\n"}, true},
		{"fluent English in title", source.Job{Title: "Backend Developer Go - Fluent English", Description: ptJob}, true},
		{"diferencial inline", source.Job{Description: ptJob + "- Inglês é um diferencial\n"}, false},
		{"avançado diferencial", source.Job{Description: ptJob + "- Inglês avançado será um diferencial\n"}, false},
		{"nice-to-have section", source.Job{Description: ptJob + "\nDiferenciais\n- Inglês avançado\n- AWS\n"}, false},
		{"bare inglês", source.Job{Description: ptJob + "- Inglês\n"}, false},
		{"local company posting in English", source.Job{LocalCompany: true, Description: enJob}, false},
		{"local company, advanced English", source.Job{LocalCompany: true, Description: enJob + "- Advanced English\n"}, true},
		{"local company, spoken English", source.Job{LocalCompany: true, Description: enJob + "- Strong written and spoken communication skills in English\n"}, true},
		{"local company, intermediate or higher", source.Job{LocalCompany: true, Description: enJob + "- Intermediate English or higher is required\n"}, true},
		{"local company, level field", source.Job{LocalCompany: true, Description: enJob + "- English level: B2 or higher\n"}, true},
		{"local company, B2+", source.Job{LocalCompany: true, Description: enJob + "- B2+ English\n"}, true},
		{"local company, at B2 level", source.Job{LocalCompany: true, Description: enJob + "- English at B2 level or higher\n"}, true},
		{"local company, proficient in the language", source.Job{LocalCompany: true, Description: enJob + "- Proficient in the English language\n"}, true},
		{"local company, English-speaking team", source.Job{LocalCompany: true, Description: enJob + "- Comfortable in an English-speaking team\n"}, true},
		{"local company, English is a plus", source.Job{LocalCompany: true, Description: enJob + "- Advanced English is a plus\n"}, false},
		{"local company, English classes", source.Job{LocalCompany: true, Description: enJob + "- English classes paid by the company\n"}, false},
		{"fluent for written docs", source.Job{Description: ptJob + "- Fluency in English is required for written documentation\n"}, true},
		{"short English text", source.Job{Description: "Go, Postgres, Kafka. Remote."}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ev := AsksEnglish(tc.job)
			if got != tc.want {
				t.Fatalf("AsksEnglish = %v (%q), want %v", got, ev, tc.want)
			}
		})
	}
}

func TestEvaluateEnglish(t *testing.T) {
	job := source.Job{Title: "Go Developer", Remote: true, Countries: []string{"Brazil"}, Description: ptJob + "- Inglês fluente\n"}
	m := testMatcher(t)
	if r := m.Evaluate(job); !r.Passed {
		t.Fatalf("english any must not filter: %q", r.Reason)
	}
	m.SetEnglish(EnglishBasic)
	r := m.Evaluate(job)
	if r.Passed || r.Reason != "asks for English" {
		t.Fatalf("english basic: passed %v reason %q", r.Passed, r.Reason)
	}
	if !slices.ContainsFunc(r.Notes, func(n string) bool { return strings.HasPrefix(n, "English: ") }) {
		t.Errorf("no English note: %v", r.Notes)
	}
	job.Description = ptJob
	if r := m.Evaluate(job); !r.Passed {
		t.Errorf("portuguese job failed: %q", r.Reason)
	}
	job.Company, job.Description = "Acme", enJob
	if r := m.Evaluate(job); r.Passed {
		t.Error("job in English by a foreign company passed")
	}
	m.SetLocalCompanies(func(c string) bool { return c == "Acme" })
	if r := m.Evaluate(job); !r.Passed {
		t.Errorf("job in English by a local company failed: %q", r.Reason)
	}
}

func TestLoadLanguagesAndEnglish(t *testing.T) {
	dir := t.TempDir()
	missing := filepath.Join(dir, "missing.yaml")
	if l, err := LoadLanguages(missing); err != nil || !slices.Equal(l, DefaultLanguages) {
		t.Fatalf("missing file: %v %v", l, err)
	}
	if e, err := LoadEnglish(missing); err != nil || e != EnglishAny {
		t.Fatalf("missing file: %v %v", e, err)
	}
	path := filepath.Join(dir, "settings.yaml")
	if err := os.WriteFile(path, []byte("levels: [mid]\nlanguages: [go, node]\nenglish: basic\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if l, err := LoadLanguages(path); err != nil || !slices.Equal(l, []Language{LanguageGo, LanguageNode}) {
		t.Fatalf("languages: %v %v", l, err)
	}
	if e, err := LoadEnglish(path); err != nil || e != EnglishBasic {
		t.Fatalf("english: %v %v", e, err)
	}
	if err := os.WriteFile(path, []byte("languages: [java]\nenglish: fluent\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadLanguages(path); err == nil {
		t.Fatal("bad language accepted")
	}
	if _, err := LoadEnglish(path); err == nil {
		t.Fatal("bad english accepted")
	}
}
