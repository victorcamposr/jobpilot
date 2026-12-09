package resume

import (
	"context"
	"strings"
	"testing"

	"github.com/victorcamposr/jobpilot/internal/llm"
	"github.com/victorcamposr/jobpilot/internal/match"
	"github.com/victorcamposr/jobpilot/internal/profile"
	"github.com/victorcamposr/jobpilot/internal/source"
)

// awsJob asks for AWS first, ahead of the skills the facts back.
var awsJob = source.Job{
	Title:   "Desenvolvedor Back-end Go",
	Company: "Example Corp",
	Description: `Requisitos
- Experiência com AWS
- Go, PostgreSQL e Redis
- Docker`,
}

// The headline is the profile's: in Portuguese it falls back to the built
// one for an English profile, and adds at most one technology the job asks
// for that a fact lists and the candidate used at work, by its acronym.
func TestHeadlineFactlessSkill(t *testing.T) {
	p := exampleProfile(t)
	for i := range p.Skills {
		if p.Skills[i].Name == "AWS" {
			p.Skills[i].Evidence = profile.EvidenceWork
			p.Skills[i].Aliases = []string{"Amazon Web Services"}
		}
	}
	// No fact lists AWS: the extra is the next work technology (PostgreSQL).
	h := headlineFor(t, p, awsJob, PT)
	if strings.Contains(h, "AWS") || strings.Contains(h, "Amazon") || h != "Desenvolvedor Back-end Go | PostgreSQL" {
		t.Errorf("headline %q names AWS, which no fact lists", h)
	}
	v := NewValidator(p, match.NewVocab(p))
	if r := v.CheckHeadline("Desenvolvedor Back-end Go | Amazon Web Services (AWS), PostgreSQL"); !strings.Contains(r, "no fact lists") {
		t.Errorf("headline with a factless skill: %q", r)
	}

	// Once a fact lists it, the headline names it by the acronym, alone.
	p.Experience[0].Facts[0].Skills = append(p.Experience[0].Facts[0].Skills, "AWS")
	if h = headlineFor(t, p, awsJob, PT); h != "Desenvolvedor Back-end Go | AWS" {
		t.Errorf("headline %q, want AWS alone", h)
	}
	// A model headline is ignored.
	reply := `{"headline": "Desenvolvedor Back-end Go | Amazon Web Services (AWS), PostgreSQL"}`
	d, err := Tailor(context.Background(), awsJob, p, Options{Lang: PT, LLM: &llm.Fake{Reply: reply}})
	if err != nil {
		t.Fatal(err)
	}
	if d.Headline != "Desenvolvedor Back-end Go | AWS" {
		t.Errorf("model headline taken: %q", d.Headline)
	}
}

// keywordJob asks for a project skill, concepts and a work technology the
// profile headline already names.
var keywordJob = source.Job{
	Title:   "Software Engineer Junior",
	Company: "Example Corp",
	Description: `Responsabilidades
- Trabalhar principalmente com Golang, Kubernetes e Kafka.
- Acompanhar métricas e logs, com troubleshooting.
- Participar de code reviews.`,
}

// The headline never turns into a list of the job's keywords: no project or
// studying skill, no concept, nothing the profile headline already names.
func TestHeadlineIsTheProfiles(t *testing.T) {
	p := exampleProfile(t)
	p.Headline = "Desenvolvedor Back-end | Go (Golang) e Python"
	p.Skills = append(p.Skills,
		profile.Skill{Name: "Logs and metrics", Aliases: []string{"logs e métricas", "métricas e logs"}, LabelPT: "Logs e métricas", Evidence: profile.EvidenceWork, Category: "observability"},
		profile.Skill{Name: "Troubleshooting", LabelPT: "Investigação de incidentes", Evidence: profile.EvidenceWork, Category: "observability"})
	p.Experience[0].Facts[0].Skills = append(p.Experience[0].Facts[0].Skills, "Logs and metrics", "Troubleshooting")
	// The profile is in English: a Portuguese headline makes it the
	// profile's language for this test.
	for i := range p.Experience {
		for j := range p.Experience[i].Facts {
			p.Experience[i].Facts[j].Text = "Desenvolvi o serviço de liquidação em Go para os lojistas da empresa."
		}
	}
	for i := range p.Projects {
		for j := range p.Projects[i].Facts {
			p.Projects[i].Facts[j].Text = "Desenvolvi uma fila de tarefas com o cluster local."
		}
	}
	d, err := Tailor(context.Background(), keywordJob, p, Options{Lang: PT})
	if err != nil {
		t.Fatal(err)
	}
	if d.Headline != p.Headline {
		t.Errorf("headline %q, want the profile's %q", d.Headline, p.Headline)
	}

	// headline_en is the English one.
	p.HeadlineEN = "Back-end Developer | Go and Python"
	d, err = Tailor(context.Background(), keywordJob, p, Options{Lang: EN})
	if err != nil {
		t.Fatal(err)
	}
	if d.Headline != p.HeadlineEN {
		t.Errorf("English headline %q, want %q", d.Headline, p.HeadlineEN)
	}
}
