package resume

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/victorcamposr/jobpilot/internal/match"
	"github.com/victorcamposr/jobpilot/internal/profile"
	"github.com/victorcamposr/jobpilot/internal/source"
)

func exampleProfile(t *testing.T) *profile.Profile {
	t.Helper()
	p, err := profile.LoadProfile(filepath.Join("..", "..", "examples", "profile.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// exampleJob is an English Go posting that names some skills of the example
// profile, one it is studying (Kafka) and some it lacks.
var exampleJob = source.Job{
	Title:   "Backend Engineer (Go)",
	Company: "Example Corp",
	Remote:  true,
	Description: `About the role
We are looking for a backend engineer to build our payments platform.

Requirements
- 3+ years of experience with Go
- PostgreSQL and Redis
- Docker and Kubernetes
- REST APIs and microservices
- Experience with Kafka

Nice to have
- gRPC
- Terraform`,
}

func newValidator(t *testing.T) *Validator {
	p := exampleProfile(t)
	return NewValidator(p, match.NewVocab(p))
}

func TestValidatorRejects(t *testing.T) {
	v := newValidator(t)
	cases := []struct {
		name, text string
		ids        []string
		scope      Scope
	}{
		{"invented skill", "Built the settlement service in Go and Kafka that moves merchant payouts.", []string{"acme-payments"}, Scope{Entry: "acme"}},
		{"invented number", "Cut the p99 latency of the checkout API from 800 ms to 90 ms with Redis.", []string{"acme-latency"}, Scope{Entry: "acme"}},
		{"spelled number", "Moved the build and deploy of fifteen services to GitHub Actions.", []string{"acme-ci"}, Scope{Entry: "acme"}},
		{"certified", "Certified engineer who built the settlement service in Go.", []string{"acme-payments"}, Scope{Entry: "acme"}},
		{"senior", "Senior engineer behind the settlement service in Go.", []string{"acme-payments"}, Scope{Entry: "acme"}},
		{"no fact id", "Built the settlement service in Go.", nil, Scope{Entry: "acme"}},
		{"unknown fact id", "Built the settlement service in Go.", []string{"nope"}, Scope{Entry: "acme"}},
		{"fact of another entry", "Runs on a local Kubernetes cluster with three replicas.", []string{"side-k8s"}, Scope{Entry: "acme"}},
		{"project fact read as work", "Backend engineer who built a Go settlement service and a small job queue with gRPC.", []string{"acme-payments", "side-queue"}, Scope{Summary: true}},
		{"studying skill in summary", "Backend engineer with AWS experience who built a settlement service in Go.", []string{"acme-payments"}, Scope{Summary: true}},
	}
	for _, c := range cases {
		if reason := v.Check(c.text, c.ids, c.scope); reason == "" {
			t.Errorf("%s: accepted %q", c.name, c.text)
		} else {
			t.Logf("%s: %s", c.name, reason)
		}
	}
}

func TestValidatorAccepts(t *testing.T) {
	v := newValidator(t)
	cases := []struct {
		name, text string
		ids        []string
		scope      Scope
	}{
		{"rephrase", "Developed a Go settlement service that pays merchants out every night, backed by PostgreSQL and Docker.", []string{"acme-payments"}, Scope{Entry: "acme"}},
		{"same numbers", "Reduced checkout API p99 latency from 800 ms to 120 ms by caching merchant data in Redis.", []string{"acme-latency"}, Scope{Entry: "acme"}},
		{"spelled number in the fact", "Runs on a local Kubernetes cluster with 3 replicas.", []string{"side-k8s"}, Scope{Entry: "side"}},
		{"translation", "Construí em Go o serviço de liquidação que paga os lojistas toda noite.", []string{"acme-payments"}, Scope{Entry: "acme"}},
		{"merge", "Built a settlement service in Go and cut checkout p99 latency from 800 ms to 120 ms with Redis.", []string{"acme-payments", "acme-latency"}, Scope{Entry: "acme"}},
		{"summary", "Backend engineer who built a Go settlement service and, in a personal project, a small job queue with gRPC.", []string{"acme-payments", "side-queue"}, Scope{Summary: true}},
	}
	for _, c := range cases {
		if reason := v.Check(c.text, c.ids, c.scope); reason != "" {
			t.Errorf("%s: refused %q: %s", c.name, c.text, reason)
		}
	}
}

func TestCheckHeadline(t *testing.T) {
	v := newValidator(t)
	if r := v.CheckHeadline("Backend Engineer | Go, PostgreSQL, Redis"); r != "" {
		t.Errorf("faithful headline refused: %s", r)
	}
	for _, h := range []string{"Senior Backend Engineer (Go)", "Backend Engineer | Go, Kafka", "Backend Engineer | Go, Terraform", "Backend Engineer with 8 years of Go"} {
		if r := v.CheckHeadline(h); r == "" {
			t.Errorf("headline accepted: %q", h)
		}
	}
}

func TestDetectLang(t *testing.T) {
	if l := DetectLang(exampleJob.Description); l != EN {
		t.Errorf("english job detected as %s", l)
	}
	if l := DetectLang("Requisitos\n- Experiência com Go e PostgreSQL\nVocê vai atuar no time de pagamentos da nossa empresa."); l != PT {
		t.Errorf("portuguese job detected as %s", l)
	}
}

func TestTailorDeterministic(t *testing.T) {
	p := exampleProfile(t)
	d, err := Tailor(context.Background(), exampleJob, p, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if d.Lang != EN || d.Mode != "deterministic" {
		t.Errorf("lang %s mode %s", d.Lang, d.Mode)
	}
	if len(d.Studying) != 1 || d.Studying[0] != "Kafka" {
		t.Errorf("studying %v, want only Kafka (AWS is not asked)", d.Studying)
	}
	kafka := 0
	for _, g := range d.Skills {
		for i, s := range g.Skills {
			switch s {
			case "AWS":
				t.Errorf("studying skill AWS listed though the job does not ask for it")
			case "Kafka":
				kafka++
				if i != len(g.Skills)-1 || g.Learning != 1 {
					t.Errorf("Kafka not at the end of its group: %+v", g)
				}
			}
		}
	}
	if kafka != 1 {
		t.Errorf("Kafka listed %d times in the skills, want 1", kafka)
	}
	for _, b := range d.allBullets() {
		if len(b.FactIDs) == 0 || !b.Original {
			t.Errorf("bullet without fact or not original: %+v", b)
		}
	}
	if got := d.Projects[0].Bullets[0].FactIDs[0]; got != "side-queue" && got != "side-k8s" {
		t.Errorf("project bullets %+v", d.Projects[0].Bullets)
	}
}

// A spelling the dictionary files under another term still counts when it
// is a skill of its own that the fact lists: the dictionary makes MariaDB a
// MySQL alias, this profile has both.
func TestValidatorSkillUnderOtherTerm(t *testing.T) {
	p := exampleProfile(t)
	p.Skills = append(p.Skills, profile.Skill{Name: "MariaDB", Evidence: profile.EvidenceProject, Category: "data"})
	for i := range p.Skills {
		if p.Skills[i].Name == "MySQL" {
			p.Skills[i].Aliases = nil
		}
	}
	p.Projects[0].Facts = append(p.Projects[0].Facts, profile.Fact{ID: "side-db", Text: "Keeps the queue state in one table.", Skills: []string{"MariaDB"}})
	if err := p.Validate(); err != nil {
		t.Fatal(err)
	}
	v := NewValidator(p, match.NewVocab(p))
	if r := v.Check("Keeps the queue state in one MariaDB table.", []string{"side-db"}, Scope{Entry: "side"}); r != "" {
		t.Errorf("refused: %s", r)
	}
	if r := v.Check("Keeps the queue state in one MySQL table.", []string{"side-db"}, Scope{Entry: "side"}); r == "" {
		t.Error("MySQL accepted for a MariaDB fact")
	}
}
