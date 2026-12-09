package resume

import (
	"context"
	"strings"
	"testing"

	"github.com/victorcamposr/jobpilot/internal/llm"
	"github.com/victorcamposr/jobpilot/internal/profile"
)

func TestTruncated(t *testing.T) {
	fact := []string{"O CI/CD sobe um cluster kind e roda os testes de ponta a ponta a cada pull request."}
	cases := []struct {
		text  string
		facts []string
		want  bool
	}{
		{"o CI/CD sobe um cluster kind", fact, true},
		{"No CI/CD, sobe um cluster kind e roda os testes de ponta a ponta a cada pull request.", fact, false},
		{"Roda os testes de ponta a ponta a cada pull request num cluster kind", fact, false},
		{"Migrou a API de pagamentos para", nil, true},
		{"Moved the build of 12 services to GitHub Actions and", nil, true},
		{"Consolidou 40 rotinas cron em 6,", nil, true},
		{"Consolidou 40 rotinas cron em 6.", nil, false},
	}
	for _, c := range cases {
		if got := truncated(c.text, c.facts); got != c.want {
			t.Errorf("truncated(%q) = %v, want %v", c.text, got, c.want)
		}
	}
}

func conceptTailor(t *testing.T) *tailor {
	p := exampleProfile(t)
	p.Skills = append(p.Skills, profile.Skill{Name: "Unit testing", LabelPT: "testes unitários", LabelEN: "unit testing", Evidence: profile.EvidenceWork, Category: "quality"})
	return &tailor{p: p}
}

func TestMidCase(t *testing.T) {
	tl := conceptTailor(t)
	cases := map[string]string{
		"Escreveu 81 Testes unitários para o módulo de cobrança.":   "Escreveu 81 testes unitários para o módulo de cobrança.",
		"Testes unitários cobrem o módulo. Testes unitários rodam.": "Testes unitários cobrem o módulo. Testes unitários rodam.",
		"Wrote 81 Unit testing suites for billing.":                 "Wrote 81 unit testing suites for billing.",
		"Uses Microservices and Docker with Go.":                    "Uses microservices and Docker with Go.",
	}
	for in, want := range cases {
		if got := tl.midCase(in); got != want {
			t.Errorf("midCase(%q) = %q, want %q", in, got, want)
		}
	}
}

// A bullet that stops where its fact goes on is refused and the fact text
// stays.
func TestRewriteArtifacts(t *testing.T) {
	p := exampleProfile(t)
	var ci profile.Fact
	for _, f := range p.Experience[0].Facts {
		if f.ID == "acme-ci" {
			ci = f
		}
	}
	words := strings.Fields(strings.TrimSuffix(ci.Text, "."))
	cut := strings.Join(words[:len(words)-3], " ")
	reply := `{"entries": [{"id": "acme", "bullets": [
		{"text": "` + cut + `", "fact_ids": ["acme-ci"]}]}]}`
	d, err := Tailor(context.Background(), exampleJob, p, Options{Lang: EN, LLM: &llm.Fake{Reply: reply}})
	if err != nil {
		t.Fatal(err)
	}
	var texts []string
	for _, b := range d.Experience[0].Bullets {
		texts = append(texts, b.Text)
	}
	all := strings.Join(texts, "\n")
	if !strings.Contains(all, ci.Text) {
		t.Errorf("the fact text did not come back: %q", all)
	}
	refused := false
	for _, r := range d.Rejections {
		refused = refused || (r.Reason == cutShortReason && strings.Contains(r.Text, cut))
	}
	if !refused {
		t.Errorf("no cut-short rejection: %+v", d.Rejections)
	}
}

// Bullets keep the action verb of the fact: a nominalized rewrite is
// refused and the prompt asks for the verb.
func TestBulletsKeepTheVerb(t *testing.T) {
	if !nounOpening("Consolidação de 110 bots em 9.") || !nounOpening("Migration of the build to GitHub Actions.") ||
		nounOpening("Consolidei 110 bots em 9.") || nounOpening("Moved the build to GitHub Actions.") {
		t.Error("nounOpening")
	}
	p := exampleProfile(t)
	reply := `{"entries": [{"id": "acme", "bullets": [
		{"text": "Migration of the build and deploy of 12 services to GitHub Actions.", "fact_ids": ["acme-ci"]}]}]}`
	var system string
	d, err := Tailor(context.Background(), exampleJob, p, Options{Lang: EN, LLM: &llm.Fake{Func: func(s, _ string) (string, error) {
		system = s
		return reply, nil
	}}})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(system, "opens with an action verb") {
		t.Error("the prompt does not ask for the action verb")
	}
	for _, b := range d.Experience[0].Bullets {
		if strings.HasPrefix(b.Text, "Migration of") {
			t.Errorf("nominalized bullet kept: %q", b.Text)
		}
	}
}

// The summary stays within 70 words: sentences go from the end, never the
// opening one nor the achievement.
func TestSummaryWordCap(t *testing.T) {
	long := strings.Repeat("word ", 40)
	tl := &tailor{ach: profile.Fact{ID: "cron", Text: "Merged 40 cron jobs into 6."}}
	d := &Doc{Summary: []Bullet{
		{Text: "Opening " + long},
		{Text: "Merged 40 cron jobs into 6.", FactIDs: []string{"cron"}, achievement: true},
		{Text: "Third " + long},
		{Text: "Fourth " + long},
	}}
	tl.capSummary(d)
	n := 0
	for _, b := range d.Summary {
		n += len(strings.Fields(b.Text))
	}
	if n > maxSummaryWords || len(d.Summary) != 2 || !d.Summary[1].achievement || !strings.HasPrefix(d.Summary[0].Text, "Opening") {
		t.Errorf("summary of %d words: %+v", n, d.Summary)
	}

	var system string
	_, err := Tailor(context.Background(), exampleJob, exampleProfile(t), Options{LLM: &llm.Fake{Func: func(s, _ string) (string, error) {
		system = s
		return `{}`, nil
	}}})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(system, "at most 70 words") {
		t.Error("the prompt does not cap the summary")
	}
}
