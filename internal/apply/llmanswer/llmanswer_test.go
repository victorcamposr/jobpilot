package llmanswer

import (
	"context"
	"strings"
	"testing"

	"github.com/victorcamposr/jobpilot/internal/apply/answer"
	"github.com/victorcamposr/jobpilot/internal/llm"
	"github.com/victorcamposr/jobpilot/internal/profile"
)

func testProfile(t *testing.T) *profile.Profile {
	t.Helper()
	p := &profile.Profile{
		Name: "Ana Example", Email: "ana@example.com", Location: "Campinas, SP",
		Skills: []profile.Skill{
			{Name: "Go", Aliases: []string{"Golang"}, Evidence: profile.EvidenceWork},
			{Name: "PostgreSQL", Aliases: []string{"Postgres"}, Evidence: profile.EvidenceWork},
			{Name: "Kubernetes", Evidence: profile.EvidenceProject},
			{Name: "Apache Kafka", Aliases: []string{"Kafka"}, Evidence: profile.EvidenceStudying},
		},
		Experience: []profile.Experience{
			{ID: "acme", Company: "Acme", Title: "Backend Developer", Start: "2023-01", Facts: []profile.Fact{
				{ID: "a1", Text: "Builds payment APIs in Go backed by PostgreSQL", Skills: []string{"Go", "PostgreSQL"}},
			}},
		},
		Projects: []profile.Project{
			{ID: "side", Name: "Side", Start: "2025-01", Stack: []string{"Go", "Kubernetes"}, Facts: []profile.Fact{
				{ID: "p1", Text: "Deploys a Go service on Kubernetes", Skills: []string{"Go", "Kubernetes"}},
			}},
		},
	}
	if err := p.Validate(); err != nil {
		t.Fatal(err)
	}
	return p
}

var job = answer.Job{Company: "Payco", Title: "Go Engineer", Description: "We build payments with Go and Kafka."}

func TestAnswer(t *testing.T) {
	long := strings.Repeat("I build payment APIs in Go. ", 30)
	cases := []struct {
		name, label, reply string
		ok                 bool
		why                string
	}{
		{"grounded", "Why do you want to join Payco?", `{"answer": "I build payment APIs in Go backed by PostgreSQL at Acme, and Payco works on payments too.", "facts": ["a1"]}`, true, ""},
		{"project named as project", "Tell us about yourself", "```json\n" + `{"answer": "I build payment APIs in Go. In a personal project I deploy a Go service on Kubernetes.", "facts": ["a1", "p1"]}` + "\n```", true, ""},
		{"project passed off as work", "Tell us about yourself", `{"answer": "I deploy Go services on Kubernetes.", "facts": ["p1"]}`, false, "project"},
		{"studying skill", "What excites you about this role?", `{"answer": "I build payment APIs in Go and Kafka.", "facts": ["a1"]}`, false, "Kafka"},
		{"number", "Why do you want to join Payco?", `{"answer": "I have built payment APIs in Go for 5 years.", "facts": ["a1"]}`, false, "number 5"},
		{"seniority", "Why do you want to join Payco?", `{"answer": "As a senior engineer I build payment APIs in Go.", "facts": ["a1"]}`, false, "senior"},
		{"no fact", "Tell us about yourself", `{"answer": "I like payments.", "facts": []}`, false, "no fact"},
		{"motivation without a fact", "Why do you want to join Payco?", `{"answer": "Payco builds the payment tools small shops rely on, and I want to work on products like that.", "facts": []}`, true, ""},
		{"motivation names an unbacked tech", "Qual motivo te fez querer se juntar ao nosso time?", `{"answer": "Quero trabalhar com Kafka na Payco.", "facts": []}`, false, "Kafka"},
		{"motivation names a number", "What excites you about this role?", `{"answer": "Payco serves 3 countries and I want to help.", "facts": []}`, false, "number 3"},
		{"motivation too long", "Why do you want to join Payco?", `{"answer": "` + strings.Repeat("I like what Payco builds. ", 19) + `", "facts": []}`, false, "words"},
		{"too long", "Why do you want to join Payco?", `{"answer": "` + long + `", "facts": ["a1"]}`, false, "words"},
		{"refused by the llm", "Why do you want to join Payco?", `{"refuse": "not enough facts"}`, false, "refused"},
		{"dash", "Why do you want to join Payco?", `{"answer": "I build payment APIs in Go — at Acme.", "facts": ["a1"]}`, false, "dash"},
	}
	for _, c := range cases {
		fake := &llm.Fake{Reply: c.reply}
		a := New(fake, testProfile(t))
		got, ok, err := a.Answer(context.Background(), answer.Field{Label: c.label, Kind: answer.KindTextarea, Required: true}, job)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if ok != c.ok {
			t.Errorf("%s: ok = %v (%v, refusals %v)", c.name, ok, got, a.Refusals)
			continue
		}
		if !ok && (len(a.Refusals) != 1 || !strings.Contains(a.Refusals[0].Reason, c.why)) {
			t.Errorf("%s: refusals %v, want one with %q", c.name, a.Refusals, c.why)
		}
	}
}

func TestOnlyOpenTextAndLanguage(t *testing.T) {
	fake := &llm.Fake{Reply: `{"answer": "Eu construo APIs de pagamento em Go com PostgreSQL na Acme.", "facts": ["a1"]}`}
	a := New(fake, testProfile(t))
	ctx := context.Background()
	if _, ok, _ := a.Answer(ctx, answer.Field{Label: "Years of experience with Go", Kind: answer.KindText}, job); ok {
		t.Fatal("answered a factual question")
	}
	if _, ok, _ := a.Answer(ctx, answer.Field{Label: "Preferred work model", Kind: answer.KindRadio, Options: []string{"Remote", "Hybrid"}}, job); ok {
		t.Fatal("answered a choice question")
	}
	if n := len(fake.Calls()); n != 0 {
		t.Fatalf("LLM called %d times for questions it does not handle", n)
	}
	got, ok, err := a.Answer(ctx, answer.Field{Label: "Por que você quer trabalhar na Payco?", Kind: answer.KindTextarea}, job)
	if err != nil || !ok {
		t.Fatalf("PT answer: %v %v %v", got, ok, a.Refusals)
	}
	call := fake.Calls()[0]
	if !strings.Contains(call.Prompt, "Brazilian Portuguese") || !strings.Contains(call.Prompt, "[a1]") || !strings.Contains(call.Prompt, "Personal project Side") {
		t.Fatalf("prompt:\n%s", call.Prompt)
	}
}

// TestResolverUsesIt wires the answerer as the Resolver fallback: a required
// open question gets the LLM answer, a refused one stays unanswered.
func TestResolverUsesIt(t *testing.T) {
	p := testProfile(t)
	fake := &llm.Fake{Func: func(_, prompt string) (string, error) {
		if strings.Contains(prompt, "excites") {
			return `{"answer": "I build payment APIs in Go backed by PostgreSQL, the same kind of work Payco does.", "facts": ["a1"]}`, nil
		}
		return `{"answer": "I am a Kafka expert.", "facts": ["a1"]}`, nil
	}}
	r := &answer.Resolver{Profile: p, Job: job, Fallback: New(fake, p)}
	a, ok, err := r.Resolve(context.Background(), answer.Field{Label: "What excites you about Payco?", Kind: answer.KindTextarea, Required: true})
	if err != nil || !ok || !strings.HasPrefix(a.Source, "llm") {
		t.Fatalf("excites: %v %v %v", a, ok, err)
	}
	if _, ok, _ := r.Resolve(context.Background(), answer.Field{Label: "Tell us about yourself", Kind: answer.KindTextarea, Required: true}); ok {
		t.Fatal("a refused answer was used")
	}
}

// A motivation question with fixed options gets options picked from the
// list, never one that claims a fact about the candidate.
func TestMotivationPick(t *testing.T) {
	opts := []string{"Atuar em um ambiente inovador", "Atuar no segmento financeiro", "Contato com pessoas que já trabalham na empresa", "Desafios no dia a dia"}
	field := answer.Field{Label: "Qual motivo te fez querer se juntar ao nosso time? *", Kind: answer.KindCheckbox, Options: opts, Required: true}
	cases := []struct {
		reply string
		want  []string
		why   string
	}{
		{`{"options": ["Atuar no segmento financeiro", "desafios no dia a dia", "Salary"]}`, []string{"Atuar no segmento financeiro", "Desafios no dia a dia"}, ""},
		{`{"options": ["Contato com pessoas que já trabalham na empresa"]}`, nil, "claim"},
		{`{"options": ["Salary"]}`, nil, "no listed option"},
		{`{"refuse": "no"}`, nil, "refused"},
	}
	for _, c := range cases {
		fake := &llm.Fake{Reply: c.reply}
		a := New(fake, testProfile(t))
		got, ok, err := a.Answer(context.Background(), field, job)
		if err != nil {
			t.Fatal(err)
		}
		if c.want == nil {
			if ok || len(a.Refusals) != 1 || !strings.Contains(a.Refusals[0].Reason, c.why) {
				t.Errorf("%s: %v %v %v", c.reply, got, ok, a.Refusals)
			}
			continue
		}
		if !ok || strings.Join(got.Values, "|") != strings.Join(c.want, "|") {
			t.Errorf("%s: %v %v", c.reply, got, ok)
		}
		if !strings.Contains(fake.Calls()[0].Prompt, "Pick 1 to 3") {
			t.Errorf("prompt: %s", fake.Calls()[0].Prompt)
		}
	}
	radio := answer.Field{Label: "Why do you want to join us?", Kind: answer.KindRadio, Options: []string{"Culture", "Salary"}}
	a := New(&llm.Fake{Reply: `{"options": ["Culture", "Salary"]}`}, testProfile(t))
	if got, ok, _ := a.Answer(context.Background(), radio, job); !ok || got.Value != "Culture" {
		t.Errorf("radio: %v %v", got, ok)
	}
}

func TestIsMotivation(t *testing.T) {
	for q, want := range map[string]bool{
		"Qual motivo te fez querer se juntar ao nosso time?": true,
		"Why do you want to join us?":                        true,
		"What excites you about this role?":                  true,
		"Por que você quer trabalhar aqui?":                  true,
		"Describe your reverse engineering experience":       false,
		"Tell us about yourself":                             false,
		"Why is the sky blue?":                               false,
	} {
		if got := answer.IsMotivation(q); got != want {
			t.Errorf("%q: %v", q, got)
		}
	}
}
