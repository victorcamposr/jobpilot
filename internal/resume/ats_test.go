package resume

import (
	"context"
	"fmt"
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
	if !slices.ContainsFunc(d.Skills, func(g SkillGroup) bool { return slices.Contains(g.Skills, "Golang (Go)") }) {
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
	eda := profile.Skill{Name: "Event-driven architecture", Aliases: []string{"event-driven", "EDA"},
		LabelPT: "Arquitetura orientada a eventos", LabelEN: "Event-driven architecture"}
	logs := profile.Skill{Name: "Logs and metrics", Aliases: []string{"observabilidade", "logs e métricas"},
		LabelPT: "Logs e métricas"}
	si := profile.Skill{Name: "Systems integration", Aliases: []string{"integrações"}, LabelPT: "Integração de sistemas"}
	cases := []struct {
		s         profile.Skill
		job       string
		lang      Lang
		out, item string
		category  string
	}{
		{aws, "", EN, "Amazon Web Services (AWS)", "Amazon Web Services (AWS)", ""},
		{aws, "AWS", PT, "Amazon Web Services (AWS)", "Amazon Web Services (AWS)", ""},
		{dlq, "DLQ", EN, "Dead Letter Queue (DLQ)", "Dead Letter Queue (DLQ)", ""},
		{k8s, "EKS", EN, "Kubernetes", "Kubernetes", ""},
		{k8s, "k8s", EN, "k8s", "k8s", ""},
		{profile.Skill{Name: "Systems integration", Aliases: []string{"integrações"}}, "integrações", PT, "Integrações", "Integrações", ""},
		// The label of the resume's language wins; the job's other word
		// follows in parentheses in the skills list.
		{eda, "", PT, "Arquitetura orientada a eventos", "Arquitetura orientada a eventos", ""},
		{eda, "event-driven", PT, "Arquitetura orientada a eventos", "Arquitetura orientada a eventos (event-driven)", ""},
		{eda, "orientada a eventos", PT, "Arquitetura orientada a eventos", "Arquitetura orientada a eventos", ""},
		{eda, "event-driven", EN, "Event-driven", "Event-driven", ""},
		{si, "integrações", PT, "Integração de sistemas", "Integração de sistemas", ""},
		{si, "integrações", EN, "Integrações", "Integrações", ""},
		// The job's word is the category heading: no parentheses.
		{logs, "observabilidade", PT, "Logs e métricas", "Logs e métricas", "Observabilidade"},
		{logs, "observabilidade", EN, "Observabilidade", "Observabilidade", "Observability"},
		{profile.Skill{Name: "observability"}, "", EN, "Observability", "Observability", ""},
	}
	for _, c := range cases {
		if got := displayName(c.s, c.job, c.lang); got != c.out {
			t.Errorf("displayName(%s, %q, %s) = %q, want %q", c.s.Name, c.job, c.lang, got, c.out)
		}
		if got := skillItem(c.s, c.job, c.lang, c.category); got != c.item {
			t.Errorf("skillItem(%s, %q, %s) = %q, want %q", c.s.Name, c.job, c.lang, got, c.item)
		}
	}
}

func TestCase(t *testing.T) {
	for in, want := range map[string]string{"observabilidade": "Observabilidade", "gRPC": "gRPC", "k8s": "k8s", "REST": "REST"} {
		if got := capItem(in); got != want {
			t.Errorf("capItem(%q) = %q", in, got)
		}
	}
	for in, want := range map[string]string{"Processamento assíncrono": "processamento assíncrono", "API versioning": "API versioning", "WhatsApp Business API": "WhatsApp Business API"} {
		if got := lowerItem(in); got != want {
			t.Errorf("lowerItem(%q) = %q", in, got)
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
	// Kafka is listed in skills, but it stays out of the coverable terms
	// and so out of InSkills.
	if slices.Contains(c.InSkills, "Kafka") || slices.Contains(c.Coverable, "Kafka") {
		t.Errorf("studying Kafka counted as coverage: %v %v", c.InSkills, c.Coverable)
	}
}

func TestShrink(t *testing.T) {
	d := tailorExample(t)
	// A category the job does not name goes first.
	d.Skills = append(d.Skills, SkillGroup{Label: "Extra", Skills: []string{"Alpha", "Beta"}, backing: [][]string{nil, nil}})
	before := len(d.Skills)
	steps := 0
	for d.Shrink(1) {
		steps++
	}
	if steps == 0 {
		t.Fatal("level 1 changed nothing")
	}
	for _, g := range d.Skills {
		if (g.Matched == 0 && g.Learning == 0) || (g.lines() > 1 && g.Matched+g.Learning != len(g.Skills)) {
			t.Errorf("group left that could lose a line: %+v", g)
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

// trimSkills takes one line per step, least relevant category first, and
// never a skill the job names.
func TestTrimSkills(t *testing.T) {
	long := func(n int) []string {
		var out []string
		for i := range n {
			out = append(out, fmt.Sprintf("Skill%02d", i))
		}
		return out
	}
	d := &Doc{Skills: []SkillGroup{
		{Label: "A", Skills: long(30), Matched: 2},
		{Label: "B", Skills: long(30), Matched: 3},
		{Label: "C", Skills: long(3), Matched: 0},
	}}
	if !d.trimSkills() || len(d.Skills) != 2 {
		t.Fatalf("unmatched category kept: %+v", d.Skills)
	}
	linesA, linesB := d.Skills[0].lines(), d.Skills[1].lines()
	if !d.trimSkills() || d.Skills[1].lines() != linesB-1 || d.Skills[0].lines() != linesA {
		t.Fatalf("step 2: A %d->%d lines, B %d->%d", linesA, d.Skills[0].lines(), linesB, d.Skills[1].lines())
	}
	for d.trimSkills() {
	}
	for _, g := range d.Skills {
		if g.lines() > 1 && len(g.Skills) > g.Matched {
			t.Errorf("wrapped line left with unmatched skills: %+v", g)
		}
		if len(g.Skills) < g.Matched {
			t.Errorf("matched skill dropped: %+v", g)
		}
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

// A second pass with better coverage loses to a first pass that left fewer
// sentences untranslated: a refused sentence falls back to the fact text,
// in the profile's language.
func TestSecondPassKeepsTranslation(t *testing.T) {
	p := exampleProfile(t)
	job := source.Job{Title: "Go Developer", Remote: true, Description: "Requirements\n- Go\n- Redis\n- PostgreSQL\n- Docker"}
	first := `{"entries": [{"id": "acme", "bullets": [
		{"text": "Construí um serviço noturno de pagamentos.", "fact_ids": ["acme-payments"]},
		{"text": "Deixei a API de checkout mais rápida, de 800 ms para 120 ms.", "fact_ids": ["acme-latency"]},
		{"text": "Levei o build e o deploy de 12 serviços para o GitHub Actions.", "fact_ids": ["acme-ci"]}]}]}`
	second := `{"entries": [{"id": "acme", "bullets": [
		{"text": "Construí em Go, com PostgreSQL e Docker, o serviço noturno de pagamentos.", "fact_ids": ["acme-payments"]},
		{"text": "Reduzi a latência p99 da API de checkout de 800 ms para 120 ms com cache em Redis.", "fact_ids": ["acme-latency"]},
		{"text": "Levei o build e o deploy de 12 serviços para o Kafka.", "fact_ids": ["acme-ci"]}]}]}`
	f := &llm.Fake{Func: func(system, prompt string) (string, error) {
		if strings.Contains(prompt, "A previous answer left these required job terms out") {
			return second, nil
		}
		return first, nil
	}}
	d, err := Tailor(context.Background(), job, p, Options{LLM: f, Lang: PT})
	if err != nil {
		t.Fatal(err)
	}
	if len(f.Calls()) != 2 {
		t.Fatalf("%d LLM calls, want 2", len(f.Calls()))
	}
	for _, b := range d.Experience[0].Bullets {
		if b.Original {
			t.Errorf("untranslated bullet kept: %q (notes %v)", b.Text, d.Notes)
		}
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

// A summary sentence that repeats a bullet goes; the skills sentence and a
// broader sentence stay.
func TestDedupeSummary(t *testing.T) {
	d := &Doc{
		Summary: []Bullet{
			{Text: "Professional experience with Go and Redis.", Original: true, skillsLine: true},
			{Text: "Cut the p99 latency of the checkout API from 800 ms to 120 ms by caching merchant data in Redis."},
			{Text: "Back-end developer focused on payment services and fast APIs."},
		},
		Experience: []Entry{{Bullets: []Bullet{
			{Text: "Cut the checkout API p99 latency from 800 ms to 120 ms by caching merchant data in Redis."},
			{Text: "Professional experience with Go and Redis at Acme."},
		}}},
	}
	(&tailor{}).dedupeSummary(d)
	if len(d.Summary) != 2 || !d.Summary[0].skillsLine || !strings.HasPrefix(d.Summary[1].Text, "Back-end developer") {
		t.Errorf("summary %+v", d.Summary)
	}
}
