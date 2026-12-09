package resume

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/victorcamposr/jobpilot/internal/match"
	"github.com/victorcamposr/jobpilot/internal/profile"
	"github.com/victorcamposr/jobpilot/internal/source"
)

// The page fit cuts first the bullet whose job terms other bullets still
// cover, not the last one: a bullet that alone names a term the job asks for
// stays.
func TestShrinkKeepsUniqueJobTerms(t *testing.T) {
	d := &Doc{
		jobWeight: map[string]map[string]float64{
			"work":   {"Go": 1},
			"events": {"Go": 1},
			"tx":     {"Go": 1},
			"k8s":    {"Kubernetes": 1},
			"tests":  {"Unit testing": 1, "Integration testing": 1},
		},
		Experience: []Entry{{ID: "job", Bullets: []Bullet{{Text: "w", FactIDs: []string{"work"}}}}},
		Projects: []Entry{{ID: "side", Bullets: []Bullet{
			{Text: "tests", FactIDs: []string{"tests"}},
			{Text: "events", FactIDs: []string{"events"}},
			{Text: "tx", FactIDs: []string{"tx"}},
			{Text: "k8s", FactIDs: []string{"k8s"}},
		}}},
	}
	d.Shrink(2)
	got := factIDs(d.Projects[0].Bullets)
	if !slices.Equal(got, []string{"tests", "events", "k8s"}) {
		t.Errorf("after the cut %v, want the Kubernetes and test bullets kept", got)
	}
}

// The page fit takes lines off the second project before it touches the
// current role.
func TestShrinkCutsCurrentRoleLast(t *testing.T) {
	bullets := func(id string, n int) []Bullet {
		var out []Bullet
		for i := range n {
			s := fmt.Sprintf("%s-%d", id, i)
			out = append(out, Bullet{Text: s, FactIDs: []string{s}})
		}
		return out
	}
	d := &Doc{
		Experience: []Entry{{Bullets: bullets("now", 4)}, {Bullets: bullets("before", 2)}},
		Projects:   []Entry{{Bullets: bullets("first", 4)}, {Bullets: bullets("second", 3)}},
	}
	var got [][4]int
	for d.Shrink(2) {
		got = append(got, [4]int{len(d.Experience[0].Bullets), len(d.Experience[1].Bullets), len(d.Projects[0].Bullets), len(d.Projects[1].Bullets)})
	}
	want := [][4]int{{4, 1, 3, 3}, {4, 1, 3, 1}, {3, 1, 3, 1}}
	if !slices.Equal(got, want) {
		t.Errorf("steps %v, want %v", got, want)
	}
}

// qualityProfile has a project fact on tests and one on an external monitor
// that only shares a term the work bullets already cover.
func qualityProfile() *profile.Profile {
	return &profile.Profile{
		Name: "Test Person", Headline: "Desenvolvedor Back-end | Go",
		Skills: []profile.Skill{
			{Name: "Go", Aliases: []string{"Golang"}, Evidence: profile.EvidenceWork, Category: "languages"},
			{Name: "Logs and metrics", Aliases: []string{"logs e métricas", "métricas, logs"}, LabelPT: "Logs e métricas", Evidence: profile.EvidenceWork, Category: "observability"},
			{Name: "Grafana", Evidence: profile.EvidenceWork, Category: "observability"},
			{Name: "Code review", LabelPT: "Revisão de código", Evidence: profile.EvidenceWork, Category: "quality"},
			{Name: "Unit testing", LabelPT: "Testes unitários", Evidence: profile.EvidenceProject, Category: "quality"},
			{Name: "Integration testing", Aliases: []string{"Testcontainers"}, LabelPT: "Testes de integração", Evidence: profile.EvidenceProject, Category: "quality"},
			{Name: "Cloudflare", Evidence: profile.EvidenceProject, Category: "cloud"},
			{Name: "Kubernetes", Evidence: profile.EvidenceProject, Category: "cloud"},
			{Name: "MariaDB", Evidence: profile.EvidenceProject, Category: "databases"},
			{Name: "MongoDB", Evidence: profile.EvidenceWork, Category: "databases"},
		},
		Experience: []profile.Experience{{
			ID: "work", Company: "Acme", Title: "Developer", Start: "2024-01",
			Facts: []profile.Fact{
				{ID: "work-go", Text: "Desenvolvo integrações em Go com processamento assíncrono.", Skills: []string{"Go"}},
				{ID: "work-logs", Text: "Investigo incidentes por logs e métricas no Grafana.", Skills: []string{"Logs and metrics", "Grafana"}},
				{ID: "work-review", Text: "Faço code review com foco em qualidade.", Skills: []string{"Code review"}},
				{ID: "work-mongo", Text: "Mantenho coleções no MongoDB.", Skills: []string{"MongoDB"}},
			},
		}},
		Projects: []profile.Project{
			{ID: "svc", Name: "svc", Stack: []string{"Go", "MariaDB"}, Start: "2025-01", Facts: []profile.Fact{
				{ID: "svc-events", Text: "Serviço em Go orientado a eventos.", Skills: []string{"Go"}},
				{ID: "svc-tx", Text: "Estado gravado numa única transação no MariaDB.", Skills: []string{"Go", "MariaDB"}},
				{ID: "svc-k8s", Text: "Deploy em Kubernetes com 3 réplicas.", Skills: []string{"Kubernetes"}},
				{ID: "svc-tests", Text: "81 testes, integração com Testcontainers e CI.", Skills: []string{"Unit testing", "Integration testing"}},
			}},
			{ID: "ops", Name: "ops", Stack: []string{"Go"}, Start: "2025-01", Facts: []profile.Fact{
				{ID: "ops-monitor", Text: "Monitor externo em Cloudflare Workers com logs e métricas.", Skills: []string{"Cloudflare", "Logs and metrics"}},
				{ID: "ops-go", Text: "Serviços em Go num servidor Linux.", Skills: []string{"Go"}},
			}},
		},
	}
}

var qualityJob = source.Job{
	Title:   "Software Engineer Junior",
	Company: "Example Corp",
	Description: `Responsabilidades
- Trabalhar principalmente com Golang e Amazon EKS.
- Criar e evoluir testes automatizados.
- Participar de code reviews e discussões técnicas.
- Acompanhar métricas, logs e alertas das aplicações.`,
}

// A job that asks for automated tests and code reviews keeps the facts that
// back them, in the bullets and in the skills, ahead of terms it does not
// ask for.
func TestQualityTermsKept(t *testing.T) {
	d, err := Tailor(context.Background(), qualityJob, qualityProfile(), Options{Lang: PT})
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"Unit testing", "Integration testing", "Code review"} {
		if !slices.Contains(d.JobTerms, name) {
			t.Errorf("job term %s not recognized: %v", name, d.JobTerms)
		}
	}
	for level := 2; level <= 3; level++ {
		d.Shrink(level)
		var ids []string
		for _, e := range append(append([]Entry(nil), d.Experience...), d.Projects...) {
			ids = append(ids, factIDs(e.Bullets)...)
		}
		if !slices.Contains(ids, "svc-tests") || !slices.Contains(ids, "work-review") {
			t.Errorf("level %d cut a fact the job asks for: %v", level, ids)
		}
		if slices.Contains(ids, "ops-monitor") && !slices.Contains(ids, "svc-k8s") {
			t.Errorf("level %d kept the monitor over Kubernetes: %v", level, ids)
		}
		skills := allSkills(d)
		for _, s := range []string{"Testes unitários", "Testes de integração", "Revisão de código"} {
			if !strings.Contains(skills, s) {
				t.Errorf("level %d: skills lost %s: %q", level, s, skills)
			}
		}
		for _, g := range d.Skills {
			if len(g.Skills) < minGroupSkills {
				t.Errorf("level %d: lone skill line %s: %v", level, g.Label, g.Skills)
			}
		}
	}
	if d.Headline != "Desenvolvedor Back-end | Go" {
		t.Errorf("headline %q", d.Headline)
	}
	if !strings.HasPrefix(d.Summary[0].Text, "Desenvolvedor back-end em Golang") {
		t.Errorf("summary opening %q", d.Summary[0].Text)
	}
	for _, b := range d.Summary {
		if v := thirdPerson(b.Text); v != "" {
			t.Errorf("third person %q in %q", v, b.Text)
		}
	}
}

// The plural of a skill's own name is its spelling ("code reviews"); a
// dictionary wording the profile does not list is not ("testes
// automatizados" for a fact on unit tests).
func TestPluralSkillForm(t *testing.T) {
	p := qualityProfile()
	v := NewValidator(p, match.NewVocab(p))
	if r := v.Check("Faço code reviews com foco em qualidade.", []string{"work-review"}, Scope{Entry: "work"}); r != "" {
		t.Errorf("plural refused: %s", r)
	}
	if r := v.Check("81 testes automatizados, integração com Testcontainers e CI.", []string{"svc-tests"}, Scope{Entry: "svc"}); r == "" {
		t.Error("dictionary wording accepted")
	}
}
