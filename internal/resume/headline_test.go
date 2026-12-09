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

// The headline names only skills a fact lists, acronyms alone.
func TestHeadlineFactlessSkill(t *testing.T) {
	p := exampleProfile(t)
	for i := range p.Skills {
		if p.Skills[i].Name == "AWS" {
			p.Skills[i].Evidence = profile.EvidenceProject
			p.Skills[i].Aliases = []string{"Amazon Web Services"}
		}
	}
	h := headlineFor(t, p, awsJob, PT)
	if strings.Contains(h, "AWS") || strings.Contains(h, "Amazon") || !strings.Contains(h, "|") {
		t.Errorf("headline %q names AWS, which no fact lists", h)
	}
	v := NewValidator(p, match.NewVocab(p))
	if r := v.CheckHeadline("Desenvolvedor Back-end Go | Amazon Web Services (AWS), PostgreSQL"); !strings.Contains(r, "no fact lists") {
		t.Errorf("headline with a factless skill: %q", r)
	}

	// Once a fact lists it, the headline names it by the acronym.
	p.Projects[0].Facts[1].Skills = append(p.Projects[0].Facts[1].Skills, "AWS")
	h = headlineFor(t, p, awsJob, PT)
	if !strings.Contains(h, "| AWS") || strings.Contains(h, "Amazon") {
		t.Errorf("headline %q, want AWS alone", h)
	}
	reply := `{"headline": "Desenvolvedor Back-end Go | Amazon Web Services (AWS), PostgreSQL"}`
	d, err := Tailor(context.Background(), awsJob, p, Options{Lang: PT, LLM: &llm.Fake{Reply: reply}})
	if err != nil {
		t.Fatal(err)
	}
	if d.Headline != "Desenvolvedor Back-end Go | AWS, PostgreSQL" {
		t.Errorf("model headline %q, want the acronym alone", d.Headline)
	}
}
