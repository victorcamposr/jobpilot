package resume

import (
	"context"
	"strings"
	"testing"

	"github.com/victorcamposr/jobpilot/internal/profile"
	"github.com/victorcamposr/jobpilot/internal/source"
)

func TestSpellBoth(t *testing.T) {
	goSk := profile.Skill{Name: "Go", Aliases: []string{"Golang"}}
	node := profile.Skill{Name: "Node.js", Aliases: []string{"NodeJS"}}
	py := profile.Skill{Name: "Python"}
	cases := []struct {
		s         profile.Skill
		item, job string
		want      string
	}{
		{goSk, "Go", "Experience with Go", "Go (Golang)"},
		{goSk, "Go", "", "Go (Golang)"},
		{goSk, "Golang", "Golang developer", "Golang (Go)"},
		{goSk, "Go", "Go and golang", "Golang (Go)"},
		{node, "Node.js", "Node.js and TypeScript", "Node.js"},
		{node, "NodeJS", "NodeJS and TypeScript", "Node.js (NodeJS)"},
		{node, "Node.js", "Node.js or nodejs", "Node.js (NodeJS)"},
		{py, "Python", "Golang and NodeJS", "Python"},
		{profile.Skill{Name: "AWS", Aliases: []string{"Amazon Web Services"}}, "Amazon Web Services (AWS)", "golang", "Amazon Web Services (AWS)"},
	}
	for _, c := range cases {
		if got := spellBoth(c.s, c.item, c.job); got != c.want {
			t.Errorf("spellBoth(%s, %q, %q) = %q, want %q", c.s.Name, c.item, c.job, got, c.want)
		}
	}
}

// The skills section writes Go and Node.js both ways once; the headline
// keeps the job's spelling alone.
func TestSkillsBothSpellings(t *testing.T) {
	skills := func(d *Doc) string {
		var b strings.Builder
		for _, g := range d.Skills {
			b.WriteString(strings.Join(g.Skills, ", ") + "\n")
		}
		return b.String()
	}
	d, err := Tailor(context.Background(), exampleJob, exampleProfile(t), Options{})
	if err != nil {
		t.Fatal(err)
	}
	if s := skills(d); strings.Count(s, "Go (Golang)") != 1 || strings.Contains(d.Headline, "Golang") {
		t.Errorf("Go job: skills %q headline %q", s, d.Headline)
	}

	job := source.Job{Title: "Desenvolvedor Golang", Remote: true, Description: "Requisitos\n- Golang\n- NodeJS\n- PostgreSQL"}
	d, _ = Tailor(context.Background(), job, nodeProfile(t), Options{})
	s := skills(d)
	if strings.Count(s, "Golang (Go)") != 1 || strings.Count(s, "Node.js (NodeJS)") != 1 {
		t.Errorf("Golang and NodeJS job: skills %q", s)
	}
	d, _ = Tailor(context.Background(), nodeJob, nodeProfile(t), Options{})
	if s := skills(d); !strings.Contains(s, "Node.js") || strings.Contains(s, "NodeJS") {
		t.Errorf("Node.js job: skills %q", s)
	}
}
