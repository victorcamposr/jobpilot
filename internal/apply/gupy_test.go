package apply

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/victorcamposr/jobpilot/internal/apply/answer"
)

func TestGupyTarget(t *testing.T) {
	cases := []struct {
		in, want string
	}{
		{"https://initech.gupy.io/jobs/12345", "https://initech.gupy.io/candidates/jobs/12345/apply?jobBoardSource=gupy_public_page"},
		{"https://initech.gupy.io/jobs/12345?jobBoardSource=gupy_public_page", "https://initech.gupy.io/candidates/jobs/12345/apply?jobBoardSource=gupy_public_page"},
		{"https://Initech.gupy.io/candidates/jobs/12345/apply", "https://initech.gupy.io/candidates/jobs/12345/apply?jobBoardSource=gupy_public_page"},
		{"https://initech.gupy.io/job/eyJqb2JJZCI6MTIzNDUsInNvdXJjZSI6ImxpbmtlZGluIn0=?jobBoardSource=linkedin", "https://initech.gupy.io/candidates/jobs/12345/apply?jobBoardSource=gupy_public_page"},
		{"https://initech.gupy.io/job/eyJqb2JJZCI6MTIzNDUsInNvdXJjZSI6ImxpbmtlZGluIn0", "https://initech.gupy.io/candidates/jobs/12345/apply?jobBoardSource=gupy_public_page"},
		{"https://initech.gupy.io/job/bm90IGpzb24", ""},
		{"https://initech.gupy.io/job/%%%", ""},
		{"https://portal.gupy.io/job/12345", ""},
		{"https://login.gupy.io/candidates/signin", ""},
		{"https://initech.gupy.io/", ""},
		{"https://initech.gupy.io.evil.example/jobs/1", ""},
		{"https://boards.greenhouse.io/initech/jobs/1", ""},
	}
	for _, c := range cases {
		got, ok := gupyTarget(c.in)
		if got != c.want || ok != (c.want != "") {
			t.Errorf("gupyTarget(%q) = %q, %v; want %q", c.in, got, ok, c.want)
		}
		if (Gupy{}).Match(c.in) != (c.want != "") {
			t.Errorf("Match(%q) = %v", c.in, !ok)
		}
	}
	if a, ok := For("https://initech.gupy.io/jobs/12345"); !ok || a.Name() != "gupy" {
		t.Errorf("For: got %v, %v; want gupy", a, ok)
	}
}

func TestGupyState(t *testing.T) {
	const app = "https://initech.gupy.io/candidates/applications/1/steps/2/curriculum"
	cases := []struct {
		name      string
		p         gupyPage
		submitted bool
		want      gupyStep
	}{
		{"sign in", gupyPage{URL: "https://login.gupy.io/candidates/signin?redirect=x", Buttons: []string{"LinkedIn"}}, false, gupySignIn},
		{"posting", gupyPage{URL: "https://initech.gupy.io/jobs/1", Heading: "Pessoa Desenvolvedora Go", Buttons: []string{"Ir para candidatura", "Candidatar-se"}}, false, gupyPosting},
		{"resume", gupyPage{URL: app, Heading: "Olá Ana, vamos continuar sua candidatura?", Buttons: []string{"Continuar"}}, false, gupyResume},
		{"additional data", gupyPage{URL: app, Heading: "Dados adicionais", Fields: 5, Buttons: []string{"Mais opções", "Salvar e continuar"}}, false, gupyForm},
		{"questions intro", gupyPage{URL: app, Heading: "Perguntas criadas pela empresa", Text: "Atenção: as respostas não poderão ser editadas depois.", Buttons: []string{"Responder agora"}}, false, gupyIntro},
		{"questions", gupyPage{URL: app, Heading: "Perguntas criadas pela empresa Initech", Fields: 3, Buttons: []string{"Salvar e continuar"}}, false, gupyForm},
		{"final", gupyPage{URL: app, Heading: "Revise sua candidatura", Buttons: []string{"Finalizar candidatura"}}, false, gupyForm},
		{"finish dialog", gupyPage{URL: app, Heading: "Perguntas criadas pela empresa Initech", Fields: 3, Buttons: []string{"Salvar e continuar"},
			Dialog: []string{"Personalizar candidatura", "Finalizar candidatura"}}, false, gupyFinish},
		{"test", gupyPage{URL: app, Heading: "Teste de lógica", Buttons: []string{"Iniciar teste"}}, false, gupyTest},
		{"done", gupyPage{URL: app, Heading: "Candidatura finalizada!", Text: "Parabéns, sua candidatura foi enviada."}, true, gupyDone},
		{"applied before", gupyPage{URL: "https://initech.gupy.io/jobs/1", Text: "Você já se candidatou para esta vaga."}, false, gupyApplied},
		{"closed", gupyPage{URL: "https://initech.gupy.io/jobs/1", Text: "Esta vaga não está mais disponível."}, false, gupyClosed},
		{"blank", gupyPage{URL: app}, false, gupyUnknown},
	}
	for _, c := range cases {
		if got := gupyState(c.p, c.submitted); got != c.want {
			t.Errorf("%s: got %d, want %d", c.name, got, c.want)
		}
	}
	if !gupyFrozen.MatchString("Atenção: as respostas não poderão ser editadas depois.") {
		t.Error("frozen notice not recognised")
	}
}

// TestGupyFixtures fills the two Gupy pages seen on a live posting: the
// "update your data" dialog is closed without touching it, every company
// question in a text box gets its short answer, and the radios say no.
func TestGupyFixtures(t *testing.T) {
	b, base := startBrowser(t)
	p, a := examples(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	in := Input{Profile: p, Answers: a, Job: Job{Job: answer.Job{Company: "Initech", Title: "Desenvolvedora Go"}}}

	page := open(t, b, base+"/gupy-questions.html")
	gp, err := readGupy(page)
	if err != nil {
		t.Fatal(err)
	}
	if st := gupyState(gp, false); st != gupyForm || gp.Fields != 3 || !gupyFrozen.MatchString(gp.Text) {
		t.Fatalf("questions page: state %d, %d fields, frozen %v", st, gp.Fields, gupyFrozen.MatchString(gp.Text))
	}
	if r, err := page.Eval(gupyDismissJS); err != nil || len(r.Value.Arr()) != 1 {
		t.Fatalf("dismiss: %v %v", r, err)
	}
	var res Result
	if err := FillForm(ctx, page, gupySpec, in, &res); err != nil {
		t.Fatal(err)
	}
	if len(res.Unanswered) > 0 {
		t.Errorf("unanswered: %+v", res.Unanswered)
	}
	got, err := page.Eval(`() => [...document.querySelectorAll('textarea')].map((t) => t.value)`)
	if err != nil {
		t.Fatal(err)
	}
	vals := got.Value.Arr()
	if len(vals) != 3 || !strings.Contains(vals[0].Str(), "CLT") || vals[1].Str() != "Não" || vals[2].Str() != "Sim" {
		t.Errorf("answers: %v", vals)
	}

	page = open(t, b, base+"/gupy-additional.html")
	res = Result{}
	if err := FillForm(ctx, page, gupySpec, in, &res); err != nil {
		t.Fatal(err)
	}
	checked, err := page.Eval(`() => [...document.querySelectorAll('input:checked')].map((i) => i.name + '=' + i.value).join(',')`)
	if err != nil {
		t.Fatal(err)
	}
	if c := checked.Value.Str(); c != "radioGroupIsIndicatedTitle=no,radioGroupIsCompanyEmployeeTitle=no" {
		t.Errorf("radios: %q (filled %+v, unanswered %+v)", c, res.Filled, res.Unanswered)
	}
}

func TestGupyNothingToFill(t *testing.T) {
	step := "https://initech.gupy.io/candidates/applications/1/steps/2/curriculum"
	save := []string{"Salvar e continuar"}
	for _, c := range []struct {
		name string
		p    gupyPage
		want bool
	}{
		{"no questions", gupyPage{URL: step, Buttons: save}, true},
		{"questions", gupyPage{URL: step, Buttons: save, Fields: 2}, false},
		{"no button", gupyPage{URL: step}, false},
		{"another page", gupyPage{URL: "https://initech.gupy.io/jobs/1", Buttons: save}, false},
	} {
		if got := gupyNothingToFill(c.p); got != c.want {
			t.Errorf("%s: got %v", c.name, got)
		}
	}
}
