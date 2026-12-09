package resume

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/victorcamposr/jobpilot/internal/llm"
	"github.com/victorcamposr/jobpilot/internal/profile"
)

func TestThirdPerson(t *testing.T) {
	cases := []struct {
		in, want string
	}{
		{"Consolidou 110 bots em 9 mantendo a mesma performance.", "Consolidou"},
		{"Desenvolvedor back-end em Go. Atua com observabilidade.", "Atua"},
		{"Desenvolvedor back-end em Go e mantém integrações por webhook.", "mantém"},
		{"Possui experiência com Go.", "Possui"},
		{"Builds payment APIs in Go.", "Builds"},
		{"Consolidei 110 bots em 9 mantendo a mesma performance.", ""},
		{"Desenvolvedor back-end em Go e Node.js, com experiência profissional em integrações.", ""},
		{"Serviço open source que consome a trilha de auditoria e detecta anomalias.", ""},
		{"Experiência com integração e entrega contínua.", ""},
		{"Integrei o ERP da Huawei conforme a lei.", ""},
		{"Estou estudando Kafka.", ""},
		{"Merged 40 cron jobs into 6 keeping the same throughput.", ""},
	}
	for _, c := range cases {
		if got := thirdPerson(c.in); got != c.want {
			t.Errorf("thirdPerson(%q) = %q, want %q", c.in, got, c.want)
		}
	}
	for _, s := range []string{"Consolidei 110 bots.", "Consolidou 110 bots.", "Atuo com Go.", "Merged 40 cron jobs.", "Builds APIs."} {
		if !opensWithVerb(s) {
			t.Errorf("opensWithVerb(%q) = false", s)
		}
	}
	for _, s := range []string{"Desenvolvedor back-end em Go.", "Back-end developer in Go.", "Engenheira de software com Go."} {
		if opensWithVerb(s) {
			t.Errorf("opensWithVerb(%q) = true", s)
		}
	}
	if pronoun("Liderei a migração da minha equipe.") != "minha" || pronoun("I led the migration.") != "I" || pronoun("Consolidei 110 bots.") != "" {
		t.Error("pronoun")
	}
	if got, ok := withoutI("I merged 40 cron jobs."); got != "Merged 40 cron jobs." || !ok {
		t.Errorf("withoutI = %q, %v", got, ok)
	}
	if _, ok := withoutI("I led my team."); ok {
		t.Error("withoutI kept a pronoun")
	}
}

// voiceProfile is pinnedProfile with the achievement written as given.
func voiceProfile(t *testing.T, text string) *profile.Profile {
	t.Helper()
	p := pinnedProfile(t)
	p.Experience[0].Facts[0].Text = text
	return p
}

const voiceOpening = `{"text": "Backend engineer building payment services in Go with PostgreSQL and Redis.", "fact_ids": ["acme-payments", "acme-cache"]}`

// isAchievementCall tells the targeted request from the full rewrite.
func isAchievementCall(system string) bool {
	return strings.Contains(system, "You write one sentence of a resume summary")
}

// Portuguese: the summary speaks like the bullets. A model sentence in the
// first person is kept; one in the third person is refused, in the rewrite
// and in the targeted request, and the fact text goes in as written.
func TestAchievementVoicePT(t *testing.T) {
	p := voiceProfile(t, "Consolidei 40 rotinas cron em 6 mantendo a mesma vazão.")
	first := `{"summary": [` + voiceOpening + `,
		{"text": "Consolidei 40 rotinas cron em 6.", "fact_ids": ["acme-cron"]}]}`
	d, err := Tailor(context.Background(), exampleJob, p, Options{Lang: PT, LLM: &llm.Fake{Reply: first}})
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Summary) < 2 || d.Summary[1].Text != "Consolidei 40 rotinas cron em 6." {
		t.Fatalf("summary %+v, want the first-person achievement second", d.Summary)
	}

	full := `{"summary": [` + voiceOpening + `,
		{"text": "Consolidou 40 rotinas cron em 6.", "fact_ids": ["acme-cron"]}]}`
	var prompts []string
	targeted := 0
	f := &llm.Fake{Func: func(system, prompt string) (string, error) {
		if isAchievementCall(system) {
			targeted++
			if !strings.Contains(system, "Consolidei") || !strings.Contains(system, "never the third person") || !strings.Contains(prompt, `"acme-cron"`) {
				t.Errorf("targeted request without the voice or the fact: %s\n%s", system, prompt)
			}
			return `{"text": "Consolidou 40 rotinas cron em 6.", "fact_ids": ["acme-cron"]}`, nil
		}
		prompts = append(prompts, prompt)
		return full, nil
	}}
	d, err = Tailor(context.Background(), exampleJob, p, Options{Lang: PT, LLM: f})
	if err != nil {
		t.Fatal(err)
	}
	if len(prompts) == 0 || !strings.Contains(prompts[0], `cites fact "acme-cron"`) || !strings.Contains(prompts[0], "(40, 6)") {
		t.Errorf("the rewrite does not require the achievement by id")
	}
	if targeted != 1 {
		t.Errorf("%d targeted requests, want 1", targeted)
	}
	if len(d.Summary) < 2 || d.Summary[1].Text != "Consolidei 40 rotinas cron em 6 mantendo a mesma vazão." {
		t.Fatalf("summary %+v, want the fact text second", d.Summary)
	}
	for _, b := range d.Summary {
		if v := thirdPerson(b.Text); v != "" {
			t.Errorf("third person (%s) in the summary: %q", v, b.Text)
		}
	}
	if !slices.ContainsFunc(d.Rejections, func(r Rejection) bool {
		return r.Where == "summary achievement" && strings.Contains(r.Reason, "third person")
	}) || !slices.ContainsFunc(d.Rejections, func(r Rejection) bool {
		return strings.HasSuffix(r.Where, "summary") && strings.Contains(r.Reason, "third person")
	}) {
		t.Errorf("third-person sentences not refused in both requests: %+v", d.Rejections)
	}
	if !slices.ContainsFunc(d.Notes, func(n string) bool { return strings.Contains(n, "with its fact text") }) {
		t.Errorf("no note on the fact text: %v", d.Notes)
	}
}

// English: the rewrite leaves the achievement out and the targeted request
// brings it; when that fails too, the fact text goes in without "I", or
// stays out when it cannot.
func TestAchievementVoiceEN(t *testing.T) {
	p := voiceProfile(t, "I merged 40 cron jobs into 6 keeping the same throughput.")
	full := `{"summary": [` + voiceOpening + `]}`
	sentence := `{"text": "Merged 40 cron jobs into 6 with the same throughput.", "fact_ids": ["acme-cron"]}`
	f := &llm.Fake{Func: func(system, prompt string) (string, error) {
		if isAchievementCall(system) {
			return sentence, nil
		}
		return full, nil
	}}
	d, err := Tailor(context.Background(), exampleJob, p, Options{Lang: EN, LLM: f})
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Summary) < 2 || d.Summary[1].Text != "Merged 40 cron jobs into 6 with the same throughput." || d.Summary[1].Original {
		t.Fatalf("summary %+v, want the targeted sentence second", d.Summary)
	}

	sentence = `{"text": "Merged cron jobs.", "fact_ids": ["acme-cron"]}` // no number
	d, _ = Tailor(context.Background(), exampleJob, p, Options{Lang: EN, LLM: f})
	if len(d.Summary) < 2 || d.Summary[1].Text != "Merged 40 cron jobs into 6 keeping the same throughput." {
		t.Fatalf("summary %+v, want the fact text without I second", d.Summary)
	}
	if !slices.ContainsFunc(d.Rejections, func(r Rejection) bool { return r.Where == "summary achievement" }) {
		t.Errorf("targeted answer without its number not refused: %+v", d.Rejections)
	}

	p = voiceProfile(t, "I merged 40 cron jobs of my team into 6.")
	d, _ = Tailor(context.Background(), exampleJob, p, Options{Lang: EN, LLM: f})
	for _, b := range d.Summary {
		if slices.Contains(b.FactIDs, "acme-cron") {
			t.Errorf("first-person achievement in the summary: %q", b.Text)
		}
	}
	if !slices.Contains(factIDs(d.Experience[0].Bullets), "acme-cron") {
		t.Error("the achievement bullet was dropped")
	}
	if !slices.ContainsFunc(d.Notes, func(n string) bool { return strings.Contains(n, "leaves out the pinned achievement") }) {
		t.Errorf("no note on the left-out achievement: %v", d.Notes)
	}
}
