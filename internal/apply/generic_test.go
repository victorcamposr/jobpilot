package apply

import (
	"context"
	"path/filepath"
	"regexp"
	"testing"
	"time"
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
		"https://example.com/jobs/1":                                   "",
	} {
		ad, ok := For(raw)
		if (want == "") != !ok || (ok && ad.Name() != want) {
			t.Errorf("%s: got %v %v, want %q", raw, ad, ok, want)
		}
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
