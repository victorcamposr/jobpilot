package match

import (
	"os"
	"path/filepath"
	"slices"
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

func TestLoadLanguages(t *testing.T) {
	dir := t.TempDir()
	missing := filepath.Join(dir, "missing.yaml")
	if l, err := LoadLanguages(missing); err != nil || !slices.Equal(l, DefaultLanguages) {
		t.Fatalf("missing file: %v %v", l, err)
	}
	path := filepath.Join(dir, "settings.yaml")
	if err := os.WriteFile(path, []byte("levels: [mid]\nlanguages: [go, node]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if l, err := LoadLanguages(path); err != nil || !slices.Equal(l, []Language{LanguageGo, LanguageNode}) {
		t.Fatalf("languages: %v %v", l, err)
	}
	if err := os.WriteFile(path, []byte("languages: [java]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadLanguages(path); err == nil {
		t.Fatal("bad language accepted")
	}
}
