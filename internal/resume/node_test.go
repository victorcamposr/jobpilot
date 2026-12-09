package resume

import (
	"context"
	"strings"
	"testing"

	"github.com/victorcamposr/jobpilot/internal/match"
	"github.com/victorcamposr/jobpilot/internal/profile"
	"github.com/victorcamposr/jobpilot/internal/source"
)

// nodeProfile is the example profile with Node.js used at work too.
func nodeProfile(t *testing.T) *profile.Profile {
	t.Helper()
	p := exampleProfile(t)
	p.Skills = append(p.Skills, profile.Skill{Name: "Node.js", Aliases: []string{"NodeJS"}, Evidence: profile.EvidenceWork, Category: "language"})
	p.Experience[0].Facts = append(p.Experience[0].Facts, profile.Fact{ID: "acme-webhooks", Text: "Wrote the merchant webhook relay in Node.js.", Skills: []string{"Node.js"}})
	return p
}

var nodeJob = source.Job{
	Title:   "Desenvolvedor Back-end Node.js",
	Company: "Example Corp",
	Remote:  true,
	Description: `Sobre a vaga
Buscamos uma pessoa para construir nossas APIs.

Requisitos
- Experiência com Node.js e TypeScript
- PostgreSQL e Redis
- Docker`,
}

func TestHasNode(t *testing.T) {
	for _, s := range []string{"Experience with Node.js", "NodeJS and PostgreSQL", "APIs in NestJS", "Node with Express"} {
		if !hasNode(source.Job{Description: s}) {
			t.Errorf("Node.js not found in %q", s)
		}
	}
	for _, s := range []string{"Each node of the cluster", "Node affinity in Kubernetes", "Express delivery"} {
		if hasNode(source.Job{Description: s}) {
			t.Errorf("Node.js found in %q", s)
		}
	}
	if !hasNode(source.Job{Tags: []string{"node"}}) {
		t.Error("node tag missed")
	}
}

// headlineFor tailors a resume and checks its headline against a validator
// that leads with the job's languages.
func headlineFor(t *testing.T, p *profile.Profile, job source.Job, lang Lang) string {
	t.Helper()
	d, err := Tailor(context.Background(), job, p, Options{Lang: lang})
	if err != nil {
		t.Fatal(err)
	}
	v := NewValidator(p, match.NewVocab(p))
	v.leads = leadLanguages(p, job)
	if r := v.CheckHeadline(d.Headline); r != "" {
		t.Errorf("own headline %q refused: %s", d.Headline, r)
	}
	return d.Headline
}

func TestHeadlineNodeJob(t *testing.T) {
	p := nodeProfile(t)
	h := headlineFor(t, p, nodeJob, PT)
	if !strings.HasPrefix(h, "Desenvolvedor Back-end Node.js") || strings.Contains(h, "Go") {
		t.Errorf("Node.js job headline %q", h)
	}
	v := NewValidator(p, match.NewVocab(p))
	v.leads = leadLanguages(p, nodeJob)
	if r := v.CheckHeadline("Desenvolvedor Back-end Go | PostgreSQL"); r != "does not name Node.js" {
		t.Errorf("Go headline for a Node.js job: %q", r)
	}

	// Without Node.js in the profile the headline keeps leading with Go.
	if h := headlineFor(t, exampleProfile(t), nodeJob, PT); !strings.HasPrefix(h, "Desenvolvedor Back-end Go") {
		t.Errorf("headline without Node.js in the profile %q", h)
	}
}

func TestHeadlineGoJob(t *testing.T) {
	h := headlineFor(t, nodeProfile(t), exampleJob, PT)
	if !strings.HasPrefix(h, "Desenvolvedor Back-end Go") || strings.Contains(h, "Node") {
		t.Errorf("Go job headline %q", h)
	}
	// In English, the profile's language, the headline is the profile's.
	if h := headlineFor(t, nodeProfile(t), exampleJob, EN); h != "Backend Engineer (Go) | PostgreSQL" {
		t.Errorf("Go job headline in English %q", h)
	}
}

func TestHeadlineGoAndNodeJob(t *testing.T) {
	job := exampleJob
	job.Description = strings.Replace(job.Description, "with Go", "with Go or Node.js", 1)
	p := nodeProfile(t)
	// The profile headline names Go; the one extra is Node.js.
	if h := headlineFor(t, p, job, EN); h != "Backend Engineer (Go) | Node.js" {
		t.Errorf("Go and Node.js job headline %q", h)
	}
	if h := headlineFor(t, p, job, PT); !strings.HasPrefix(h, "Desenvolvedor Back-end Go e Node.js") {
		t.Errorf("Go and Node.js job headline in Portuguese %q", h)
	}
	v := NewValidator(p, match.NewVocab(p))
	v.leads = leadLanguages(p, job)
	if r := v.CheckHeadline("Back-end Developer (Go) | PostgreSQL"); r != "does not name Node.js" {
		t.Errorf("headline without Node.js for a job asking both: %q", r)
	}
}
