package apply

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/victorcamposr/jobpilot/internal/apply/answer"
)

func TestInhireBlockField(t *testing.T) {
	cases := []struct {
		b        inhireBlock
		kind     answer.Kind
		label    string
		required bool
		err      bool
	}{
		{inhireBlock{Label: "Qual seu nível de proficiência em inglês: *", Options: []string{"Básico", "Intermediário"}, Text: "Qual seu nível"},
			answer.KindRadio, "Qual seu nível de proficiência em inglês:", true, false},
		{inhireBlock{Label: "Quais ferramentas você usa? *", Options: []string{"Go", "Python"}, Text: "Quais ferramentas você usa? * Escolha quantas quiser Go Python"},
			answer.KindCheckbox, "Quais ferramentas você usa?", true, false},
		{inhireBlock{Label: "Conte sobre você", Input: "textarea"}, answer.KindTextarea, "Conte sobre você", false, false},
		{inhireBlock{Label: "Data de nascimento *", Input: "text"}, answer.KindText, "Data de nascimento", true, false},
		{inhireBlock{Label: "Anos de experiência *", Input: "number"}, answer.KindNumber, "Anos de experiência", true, false},
		{inhireBlock{Label: "Envie seu portfólio *", Type: "file-block"}, "", "Envie seu portfólio", true, true},
	}
	for _, c := range cases {
		f, err := c.b.field()
		if (err != nil) != c.err {
			t.Errorf("%q: err %v", c.b.Label, err)
			continue
		}
		if f.Label != c.label || f.Required != c.required || (!c.err && f.Kind != c.kind) {
			t.Errorf("%q: got %q %v %q, want %q %v %q", c.b.Label, f.Label, f.Required, f.Kind, c.label, c.required, c.kind)
		}
	}
}

func TestInhireStep(t *testing.T) {
	b, base := startBrowser(t)
	p, a := examples(t)
	page := open(t, b, base+"/inhire-diversity.html")
	var res Result
	fl := newFiller(page, Input{Profile: p, Answers: a, DryRun: true}, &res)
	site := Sites[1]
	if site.Name != "inhire" {
		t.Fatalf("Sites[1] = %s", site.Name)
	}
	if err := inhireStep(context.Background(), fl, site); err != nil {
		t.Fatal(err)
	}
	got := res.FilledMap()
	if got["Você pertence a um dos grupos abaixo?"] != "Prefiro não responder" {
		t.Errorf("group: %+v", res.Filled)
	}
	if got["Qual é a sua identidade de gênero?"] != "Prefiro não responder" {
		t.Errorf("gender picker: %+v / %+v", res.Filled, res.Unanswered)
	}
	r, err := page.Eval(`() => [document.getElementById('g3').checked, document.getElementById('g1').checked, document.getElementById('h1').checked,
		document.querySelector('[name="questionsDiversity.gender"]').value]`)
	if err != nil {
		t.Fatal(err)
	}
	if v := r.Value.Arr(); !v[0].Bool() || v[1].Bool() || v[2].Bool() || v[3].Str() != "Prefiro não responder" {
		t.Errorf("page state %v", r.Value)
	}
	// The example answers say nothing about PcD: the question stays open,
	// with its options for answers.yaml.
	var pcd *Question
	for i, q := range res.Unanswered {
		if strings.HasPrefix(q.Label, "Deseja se candidatar") {
			pcd = &res.Unanswered[i]
		}
	}
	if pcd == nil || len(pcd.Options) != 2 || len(res.Unanswered) != 1 {
		t.Errorf("unanswered: %+v", res.Unanswered)
	}
	if boxID("#country") != "country" || boxID(`[id="a.b"]`) != "a.b" || boxID(".x") != "" {
		t.Error("boxID")
	}
}

// The site removes the questions iframe after the last answer.
func TestInhireFrameGone(t *testing.T) {
	b, base := startBrowser(t)
	page := open(t, b, base+"/inhire-diversity.html")
	page.MustEval(`() => new Promise(done => {
		const f = document.createElement('iframe');
		f.id = 'questions';
		f.srcdoc = '<button>Enviar</button>';
		f.onload = () => done();
		document.body.appendChild(f);
	})`)
	frame, err := page.MustElement("#questions").Frame()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := inhireBlockNow(frame); err != nil {
		t.Fatalf("with the frame open: %v", err)
	}
	page.MustEval(`() => document.querySelector('#questions').remove()`)
	if err := inhireClick(context.Background(), frame, inhireMarkJS, inhireSend, false); err == nil {
		t.Error("click on a closed frame: no error")
	}
	if _, err := inhireBlockNow(frame); err == nil {
		t.Error("question of a closed frame: no error")
	}
}

// Opening the questionnaire registers the application, so a dry run must
// leave the button alone.
func TestInhireDryRunDoesNotRegister(t *testing.T) {
	b, base := startBrowser(t)
	p, a := examples(t)
	page := open(t, b, base+"/inhire-diversity.html")
	if _, err := page.Eval(`() => {
		history.pushState({}, '', '/vagas/00000000-0000-0000-0000-000000000000/x');
		window.fetch = async () => ({ok: true, json: async () => ({typeformId: 'f1'})});
		window.clicks = 0;
		const b = document.createElement('button');
		b.id = 'go'; b.type = 'button'; b.textContent = 'Continuar'; b.onclick = () => window.clicks++;
		document.body.append(b);
	}`); err != nil {
		t.Fatal(err)
	}
	in := Input{Profile: p, Answers: a, DryRun: true, Screenshot: filepath.Join(t.TempDir(), "s.png")}
	c := common{spec: FormSpec{Root: "body", Submit: "#go"}}
	res, handled, err := inhireQuestionnaire(context.Background(), page, c, in, Result{})
	if err != nil || !handled || res.Status != StatusDryRunOK || res.Note != inhireDryNote {
		t.Fatalf("handled %v, err %v, result %+v", handled, err, res)
	}
	if r, err := page.Eval(`() => window.clicks`); err != nil || r.Value.Int() != 0 {
		t.Fatalf("clicks %v, err %v", r, err)
	}
}
