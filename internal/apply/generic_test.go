package apply

import (
	"context"
	"path/filepath"
	"regexp"
	"testing"
	"time"

	"github.com/victorcamposr/jobpilot/internal/apply/answer"
)

func TestJobbolTarget(t *testing.T) {
	got := jobbolTarget("https://www.jobbol.com.br/vaga/222208-desenvolvedor-backend-golang-aws-pleno?cidade=3830&utm_source=LinkedIn")
	if got != "https://www.jobbol.com.br/candidatura/222208/3830" {
		t.Errorf("target: %s", got)
	}
	if got := jobbolTarget("https://www.jobbol.com.br/vaga/222208-x"); got != "https://www.jobbol.com.br/vaga/222208-x" {
		t.Errorf("no city: %s", got)
	}
}

func TestGenericMatch(t *testing.T) {
	for raw, want := range map[string]string{
		"https://lp.cloudwalk.io/jobs/backend-engineer-x?src=Linkedin": "cloudwalk",
		"https://www.jobbol.com.br/vaga/1-x?cidade=2":                  "jobbol",
		"https://acme.inhire.app/vagas/0f1e2d3c/x?source=linkedin":     "inhire",
		"https://inhire.app.example.com/vagas/1":                       "",
		"https://example.com/jobs/1":                                   "",
	} {
		ad, ok := For(raw)
		if (want == "") != !ok || (ok && ad.Name() != want) {
			t.Errorf("%s: got %v %v, want %q", raw, ad, ok, want)
		}
	}
}

func TestDropdownTexts(t *testing.T) {
	opts := dropdownTexts([]string{"Brasil (BR)", "Campinas do Piauí - PI", "Campinas - SP"})
	if opts[0] != "Brasil" || opts[2] != "Campinas, SP" {
		t.Fatalf("texts: %q", opts)
	}
	if i := pickSuggestion("Brasil", opts); i != 0 {
		t.Errorf("country: %d", i)
	}
	if i := pickSuggestion("Campinas, SP, Brasil", opts); i != 2 {
		t.Errorf("city: %d", i)
	}
}

func TestGenericSteps(t *testing.T) {
	b, base := startBrowser(t)
	p, a := examples(t)
	site := Site{
		Name:   "steps",
		Spec:   FormSpec{Root: "#apply-form", Ignore: []string{"[aria-hidden='true']", "[data-jp-done]"}, Box: "#apply-form fieldset", BoxLabel: "legend, label"},
		Ready:  "#apply-form #full-name",
		Next:   regexp.MustCompile(`(?i)^\s*next\b`),
		Submit: regexp.MustCompile(`(?i)^\s*submit`),
	}
	page, err := b.NewPage()
	if err != nil {
		t.Fatal(err)
	}
	defer page.Close()
	in := Input{Job: Job{ApplyURL: base + "/generic-steps.html"}, Profile: p, Answers: a, DryRun: true,
		Screenshot: filepath.Join(t.TempDir(), "apply-steps.png")}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	res, err := Generic{Site: site}.Apply(ctx, page, in)
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != StatusDryRunOK {
		t.Fatalf("status %s %q, unanswered %+v", res.Status, res.Note, res.Unanswered)
	}
	seen := map[string]int{}
	for _, f := range res.Filled {
		seen[f.Label]++
	}
	for _, l := range []string{"Full name*(required)", "Email*(required)", "Phone*", "What level of Portuguese do you have?*",
		"By applying for this position, your data will be processed as per Acme's Privacy Policy.",
		"Acme is not responsible for visa issuance in the candidate's country. Please, confirm that you read it."} {
		if seen[l] != 1 {
			t.Errorf("%q filled %d times: %+v", l, seen[l], res.Filled)
		}
	}
	if el, err := page.Element("[data-jp-submit]"); err != nil || el.MustText() != "Submit application" {
		t.Errorf("submit button not marked: %v", err)
	}
}

func TestMaskedHolds(t *testing.T) {
	for _, c := range []struct {
		got, typed string
		want       bool
	}{
		{"R$ 9.000,00", "9000", true},
		{"+55 19 90000-0000", "19 90000-0000", true},
		{"(19) 90000-0000", "19900000000", true},
		{"R$ 1.500.018.000,00", "R$ 15.000 a R$ 18.000 (PJ)", false},
		{"", "9000", false},
		{"Campinas", "Campinas", false},
	} {
		if got := maskedHolds(c.got, c.typed); got != c.want {
			t.Errorf("maskedHolds(%q, %q) = %v", c.got, c.typed, got)
		}
	}
}

func TestConfirmed(t *testing.T) {
	for text, want := range map[string]bool{
		"Inscrição feita com sucesso! Você se inscreveu na vaga X.": true,
		"Inscrição feita com sucesso!":                                 true,
		"Thank you for applying!":                                      true,
		"Sua aplicação foi recebida. Após a análise do seu perfil":     true,
		"CANDIDATURA REALIZADA COM SUCESSO!":                           true,
		"Candidatura finalizada!":                                      true,
		"Inscrição recebida":                                           true,
		"Finalizar candidatura":                                        false,
		"Candidatar-se para a vaga":                                    false,
	} {
		if got := confirmed(text); got != want {
			t.Errorf("confirmed(%q) = %v", text, got)
		}
	}
}

func TestLocationQueries(t *testing.T) {
	qs := locationQueries("São Paulo", "Brazil")
	if len(qs) != 3 || qs[1].text != "São Paulo, Brazil" || qs[2].text != "Brazil" {
		t.Fatalf("queries: %+v", qs)
	}
	islands := []string{"Isle of Man", "Christmas Island", "Saint Pierre and Miquelon", "Sao Tome and Principe"}
	for i, q := range qs {
		if got := q.pick(islands); got >= 0 {
			t.Errorf("query %d picked %q", i, islands[got])
		}
	}
	if got := qs[0].pick([]string{"São Paulo, State of São Paulo, Brazil"}); got != 0 {
		t.Errorf("city: %d", got)
	}
	if got := qs[1].pick([]string{"Brazil", "Sao Paulo, Brazil"}); got != 1 {
		t.Errorf("city with country: %d", got)
	}
	// The country alone takes only the country itself.
	if got := qs[2].pick([]string{"Brazilian Antarctica", "Brazil"}); got != 1 {
		t.Errorf("country: %d", got)
	}
	if qs := locationQueries("Brazil", "Brazil"); len(qs) != 1 {
		t.Errorf("country answer: %d queries", len(qs))
	}
	if qs := locationQueries("Remote", ""); len(qs) != 1 {
		t.Errorf("no country: %d queries", len(qs))
	}
	if !answer.IsLocation("Location*") || !answer.IsLocation("Where are you currently based?") || answer.IsLocation("Country") {
		t.Error("IsLocation")
	}
}
