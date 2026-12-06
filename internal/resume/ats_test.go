package resume

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/victorcamposr/jobpilot/internal/llm"
	"github.com/victorcamposr/jobpilot/internal/profile"
	"github.com/victorcamposr/jobpilot/internal/source"
)

// A dictionary alias the profile does not list is not backed by the skill:
// a fact about Kubernetes does not back "EKS".
func TestValidatorSpelling(t *testing.T) {
	v := newValidator(t)
	if r := v.Check("Runs on an EKS cluster with three replicas.", []string{"side-k8s"}, Scope{Entry: "side"}); r == "" {
		t.Error("EKS accepted on a Kubernetes fact")
	}
	if r := v.Check("Runs on a local k8s cluster with three replicas.", []string{"side-k8s"}, Scope{Entry: "side"}); r != "" {
		t.Errorf("profile alias refused: %s", r)
	}
	if r := v.Check("Built the settlement service in Golang that pays merchants every night.", []string{"acme-payments"}, Scope{Entry: "acme"}); r != "" {
		t.Errorf("Golang refused: %s", r)
	}
}

func TestHeadlineRules(t *testing.T) {
	v := newValidator(t)
	for _, h := range []string{"Software Engineer | Go", "Back-end Developer | Python, SQL"} {
		if r := v.CheckHeadline(h); r == "" {
			t.Errorf("headline without back-end or Go accepted: %q", h)
		}
	}
	p := exampleProfile(t)
	job := exampleJob
	job.Description = strings.Replace(job.Description, "with Go", "with Golang", 1)
	d, err := Tailor(context.Background(), job, p, Options{Lang: PT})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(d.Headline, "Desenvolvedor Back-end Golang") {
		t.Errorf("headline %q", d.Headline)
	}
	if r := v.CheckHeadline(d.Headline); r != "" {
		t.Errorf("own headline refused: %s", r)
	}
	if d.Skills[0].Skills[0] != "Golang" && !slices.ContainsFunc(d.Skills, func(g SkillGroup) bool { return slices.Contains(g.Skills, "Golang") }) {
		t.Errorf("skills do not mirror Golang: %+v", d.Skills)
	}
	if d.Headings()[0] != "Resumo Profissional" {
		t.Errorf("headings %v", d.Headings())
	}
}

func TestDisplayName(t *testing.T) {
	aws := profile.Skill{Name: "AWS", Aliases: []string{"Amazon Web Services"}}
	dlq := profile.Skill{Name: "Dead letter queue", Aliases: []string{"DLQ"}}
	k8s := profile.Skill{Name: "Kubernetes", Aliases: []string{"k8s"}}
	cases := []struct {
		s        profile.Skill
		job, out string
	}{
		{aws, "", "Amazon Web Services (AWS)"},
		{aws, "AWS", "Amazon Web Services (AWS)"},
		{dlq, "DLQ", "Dead Letter Queue (DLQ)"},
		{k8s, "EKS", "Kubernetes"},
		{k8s, "k8s", "k8s"},
		{profile.Skill{Name: "Systems integration", Aliases: []string{"integrações"}}, "integrações", "Integrações"},
	}
	for _, c := range cases {
		if got := displayName(c.s, c.job); got != c.out {
			t.Errorf("displayName(%s, %q) = %q, want %q", c.s.Name, c.job, got, c.out)
		}
	}
}

func TestFileBase(t *testing.T) {
	if got := FileBase("Ana Maria Exemplo", "Ação & Cia. Ltda"); got != "Ana-Exemplo-CV-acao-cia-ltda" {
		t.Errorf("got %q", got)
	}
	if got := FileBase("Ana", ""); got != "Ana-CV" {
		t.Errorf("got %q", got)
	}
}

func TestCoverageAndSummary(t *testing.T) {
	d := tailorExample(t)
	c := d.Coverage()
	// Terraform is nice-to-have: neither required nor a required gap.
	if slices.Contains(c.Required, "Terraform") {
		t.Errorf("nice-to-have counted as required: %v", c.Required)
	}
	if !slices.Contains(c.Studying, "Kafka") {
		t.Errorf("studying %v", c.Studying)
	}
	if c.SkillsPct() != 100 {
		t.Errorf("skills coverage %d%%: %v of %v", c.SkillsPct(), c.InSkills, c.Coverable)
	}
	if len(c.InSummary) < 3 {
		t.Errorf("summary names %v", c.InSummary)
	}
	if strings.Contains(d.Summary[0].Text, "Kafka") {
		t.Errorf("studying skill in the summary: %s", d.Summary[0].Text)
	}
}

func TestShrink(t *testing.T) {
	d := tailorExample(t)
	before := len(d.Skills)
	if !d.Shrink(1) {
		t.Fatal("level 1 changed nothing")
	}
	for _, g := range d.Skills {
		if g.Matched != len(g.Skills) {
			t.Errorf("unmatched skills left: %+v", g)
		}
	}
	if len(d.Skills) >= before {
		t.Errorf("no group dropped: %d -> %d", before, len(d.Skills))
	}
	d.Shrink(3)
	if len(d.Experience[0].Bullets) > 2 || len(d.Projects) > 1 {
		t.Errorf("level 3: %d bullets, %d projects", len(d.Experience[0].Bullets), len(d.Projects))
	}
}

// The second LLM pass runs when the bullets miss terms the facts back, and
// its answer is kept when it covers more.
func TestSecondPass(t *testing.T) {
	p := exampleProfile(t)
	job := source.Job{Title: "Go Developer", Remote: true, Description: "Requirements\n- Go\n- Redis\n- PostgreSQL\n- Docker"}
	first := `{"entries": [{"id": "acme", "bullets": [
		{"text": "Built a nightly payout service.", "fact_ids": ["acme-payments"]},
		{"text": "Made the checkout API faster, from 800 ms to 120 ms.", "fact_ids": ["acme-latency"]}]}]}`
	second := `{"entries": [{"id": "acme", "bullets": [
		{"text": "Built a nightly payout service in Go with PostgreSQL and Docker.", "fact_ids": ["acme-payments"]},
		{"text": "Cut checkout API p99 latency from 800 ms to 120 ms by caching merchant data in Redis.", "fact_ids": ["acme-latency"]}]}]}`
	f := &llm.Fake{Func: func(system, prompt string) (string, error) {
		if strings.Contains(prompt, "A previous answer left these required job terms out") {
			return second, nil
		}
		return first, nil
	}}
	d, err := Tailor(context.Background(), job, p, Options{LLM: f})
	if err != nil {
		t.Fatal(err)
	}
	if len(f.Calls()) != 2 {
		t.Fatalf("%d LLM calls, want 2", len(f.Calls()))
	}
	if !strings.Contains(d.Experience[0].Bullets[0].Text, "PostgreSQL") || d.Coverage().BackedPct() < minBackedPct {
		t.Errorf("second pass not kept: %+v %v", d.Experience[0].Bullets, d.Notes)
	}
}

// Typographic characters from the model become plain ones.
func TestPlain(t *testing.T) {
	if got := plain("Go — “fast”…"); got != `Go - "fast"...` {
		t.Errorf("got %q", got)
	}
}

func TestPDFInfo(t *testing.T) {
	browser, err := FindBrowser()
	if err != nil {
		t.Skip(err)
	}
	dir := t.TempDir()
	html := filepath.Join(dir, "x.html")
	if err := os.WriteFile(html, []byte("<html><head><title>x</title></head><body>hi</body></html>"), 0o600); err != nil {
		t.Fatal(err)
	}
	pdf := filepath.Join(dir, "x.pdf")
	if err := PrintPDF(context.Background(), browser, html, pdf); err != nil {
		t.Fatal(err)
	}
	if err := SetPDFInfo(pdf, "Ana Exemplo - Currículo", "Ana Exemplo"); err != nil {
		t.Fatal(err)
	}
	title, author, err := PDFMeta(pdf)
	if err != nil || title != "Ana Exemplo - Currículo" || author != "Ana Exemplo" {
		t.Errorf("title %q author %q err %v", title, author, err)
	}
	if text, _, err := PDFText(pdf); err != nil || !strings.Contains(text, "hi") {
		t.Errorf("PDF no longer readable: %q %v", text, err)
	}
}
