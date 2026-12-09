package resume

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/victorcamposr/jobpilot/internal/match"
	"github.com/victorcamposr/jobpilot/internal/profile"
	"github.com/victorcamposr/jobpilot/internal/source"
)

// A studying skill the job asks for (Kafka) is listed at the end of its
// category's skill group, with no label of its own; report.md lists it as
// listed with no bullet, and the lint never counts it as covered.
func TestStudyingListedInSkills(t *testing.T) {
	p := exampleProfile(t)
	for _, lang := range []Lang{PT, EN} {
		d, err := Tailor(context.Background(), exampleJob, p, Options{Lang: lang})
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Contains(d.Studying, "Kafka") {
			t.Fatalf("studying %v, want Kafka", d.Studying)
		}
		html, err := RenderHTML(d)
		if err != nil {
			t.Fatal(err)
		}
		docx, err := RenderDOCX(d)
		if err != nil {
			t.Fatal(err)
		}
		text, err := DOCXText(docx)
		if err != nil {
			t.Fatal(err)
		}
		for _, out := range []string{string(html), text} {
			if !strings.Contains(out, "Kafka") {
				t.Errorf("%s: Kafka is not in the skills section", lang)
			}
			if strings.Contains(out, "Em estudo") || strings.Contains(out, "Currently learning") {
				t.Errorf("%s: a learning label is on the resume", lang)
			}
		}
		for _, b := range d.allBullets() {
			if strings.Contains(b.Text, "Kafka") {
				t.Errorf("%s: Kafka in a bullet: %s", lang, b.Text)
			}
		}
		if strings.Contains(d.Headline, "Kafka") {
			t.Errorf("%s: Kafka in the headline: %s", lang, d.Headline)
		}
		if r := Report(d, ReportInput{}); !strings.Contains(r, "Studying (listed in skills, no bullet backs it): Kafka") {
			t.Errorf("%s: report does not list Kafka as studying", lang)
		}
		l := Lint(d, p, "pdf", text, 1)
		if slices.Contains(l.Covered, "kafka") || slices.Contains(l.Covered, "Kafka") {
			t.Errorf("%s: lint counts the studying Kafka as present: %v", lang, l.Covered)
		}
		for _, pr := range l.Problems {
			if strings.Contains(pr, "studying") {
				t.Errorf("%s: lint flags the skills section: %s", lang, pr)
			}
		}
	}
}

// A job that does not name a studying skill does not get it.
func TestStudyingNotAsked(t *testing.T) {
	job := exampleJob
	job.Description = strings.ReplaceAll(job.Description, "- Experience with Kafka\n", "")
	d, err := Tailor(context.Background(), job, exampleProfile(t), Options{})
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Studying) != 0 {
		t.Errorf("studying %v, want none", d.Studying)
	}
	for _, g := range d.Skills {
		if g.Learning != 0 || slices.Contains(g.Skills, "Kafka") || slices.Contains(g.Skills, "AWS") {
			t.Errorf("studying skill listed though the job does not ask for it: %+v", g)
		}
	}
}

// At most maxStudying studying skills are listed, the job's first ones.
func TestStudyingCap(t *testing.T) {
	p := exampleProfile(t)
	for _, n := range []string{"RabbitMQ", "Elixir", "Scala", "Haskell"} {
		p.Skills = append(p.Skills, profile.Skill{Name: n, Evidence: profile.EvidenceStudying, Category: "languages"})
	}
	job := source.Job{
		Title:       "Backend Engineer (Go)",
		Description: "Requirements\n- Go and PostgreSQL\n- Haskell\n- Scala\n- Elixir\n- RabbitMQ\n- Kafka\n- AWS",
	}
	d, err := Tailor(context.Background(), job, p, Options{})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"Haskell", "Scala", "Elixir", "RabbitMQ", "Kafka"}
	if !slices.Equal(d.Studying, want) {
		t.Errorf("studying %v, want %v", d.Studying, want)
	}
	listed := 0
	for _, g := range d.Skills {
		listed += g.Learning
	}
	if listed != maxStudying {
		t.Errorf("%d studying skills listed, want %d", listed, maxStudying)
	}
}

// The validator refuses a studying skill in a bullet and in the summary,
// and the lint flags one that reaches a bullet.
func TestStudyingRefusedInProse(t *testing.T) {
	p := exampleProfile(t)
	v := NewValidator(p, match.NewVocab(p))
	text := "Built the settlement service in Go and Kafka that moves merchant payouts."
	for _, scope := range []Scope{{Entry: "acme"}, {Summary: true}} {
		if reason := v.Check(text, []string{"acme-payments"}, scope); !strings.Contains(reason, "still being studied") {
			t.Errorf("scope %+v: reason %q, want the studying refusal", scope, reason)
		}
	}

	d := tailorExample(t)
	d.Experience[0].Bullets[0].Text = text
	l := Lint(d, p, "pdf", "", 1)
	if !slices.Contains(l.Problems, "studying skill outside the skills section: Kafka") {
		t.Errorf("lint problems %v, want Kafka flagged", l.Problems)
	}
}
