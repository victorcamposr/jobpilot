package apply

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/victorcamposr/jobpilot/internal/apply/answer"
	"github.com/victorcamposr/jobpilot/internal/profile"
)

func linkedinSpec(in Input) FormSpec {
	return FormSpec{Script: linkedinJS, AllowEmpty: true, Autocomplete: "[data-jp-typeahead]", Suggestions: `[role="option"]`,
		Preset: linkedInPreset(in)}
}

func TestEasyApplyFixtures(t *testing.T) {
	b, base := startBrowser(t)
	cases := []struct {
		file    string
		fields  []wantField
		buttons string
		counter string
		resumes int
	}{
		{"linkedin-easyapply-contact.html", []wantField{
			{"Email", answer.KindSelect, true},
			{"Código do país", answer.KindSelect, true},
			{"Phone", answer.KindTel, true},
		}, "submit", "", 26},
		{"linkedin-easyapply-questions.html", []wantField{
			{"What is your level of proficiency", answer.KindSelect, true},
			{"Qual a sua pretensão salarial", answer.KindText, true},
			{"Você possui experiência profissional", answer.KindRadio, true},
			{"Você já trabalhou com arquiteturas", answer.KindRadio, true},
			{"Esta posição exige início da jornada", answer.KindRadio, true},
		}, "review", "3 de 4", 0},
	}
	for _, c := range cases {
		t.Run(c.file, func(t *testing.T) {
			page := open(t, b, base+"/"+c.file)
			fields, err := Discover(page, FormSpec{Script: linkedinJS})
			if err != nil {
				t.Fatal(err)
			}
			for _, f := range fields {
				t.Logf("%s %q required=%v options=%d value=%q", f.Kind, f.Label, f.Required, len(f.Options), f.Value)
			}
			if len(fields) != len(c.fields) {
				t.Fatalf("%d fields, want %d", len(fields), len(c.fields))
			}
			for i, w := range c.fields {
				f := fields[i]
				if f.Kind != w.kind || f.Required != w.required || !strings.HasPrefix(f.Label, w.label) || f.Label == "" {
					t.Errorf("field %d: %s %q required=%v, want %s %q required=%v", i, f.Kind, f.Label, f.Required, w.kind, w.label, w.required)
				}
				if strings.Contains(strings.ToLower(f.Label), "siga") || strings.HasSuffix(f.Label, ".pdf") {
					t.Errorf("field %d is the follow box or a resume: %q", i, f.Label)
				}
			}
			st, err := easyApplyState(page)
			if err != nil {
				t.Fatal(err)
			}
			if !st.Open || strings.Join(st.Buttons, ",") != c.buttons || !strings.HasPrefix(st.Counter, c.counter) {
				t.Errorf("state: %+v", st)
			}
			cards, err := resumeCards(page)
			if err != nil {
				t.Fatal(err)
			}
			if len(cards) != c.resumes || (c.resumes > 0 && (!cards[0].Checked || cards[1].Checked)) {
				t.Errorf("resume cards: %+v", cards)
			}
		})
	}
}

func TestEasyApplyContactFill(t *testing.T) {
	b, base := startBrowser(t)
	p, a := examples(t)
	page := open(t, b, base+"/linkedin-easyapply-contact.html")
	in := Input{Profile: p, Answers: a, DryRun: true}
	var res Result
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if err := unfollowCompany(page, &res); err != nil {
		t.Fatal(err)
	}
	if len(res.Filled) != 1 || res.Filled[0].Source != "policy" {
		t.Errorf("follow box not found checked: %+v", res.Filled)
	}
	if n, err := page.Elements(`[data-view-name="follow-company-unify"][data-jp-follow="1"]`); err != nil || len(n) != 1 {
		t.Errorf("the click did not go to the follow box (%d, %v)", len(n), err)
	}
	res.Filled = nil
	if err := FillForm(ctx, page, linkedinSpec(in), in, &res); err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, f := range res.Filled {
		got[f.Label] = f.Value
	}
	t.Logf("filled: %v unanswered: %v", got, res.Unanswered)
	for label, want := range map[string]string{
		"Código do país": "(+55)",
		"Phone":          NationalPhone(p.Phone),
		"Email":          "candidate@example.com",
	} {
		v := ""
		for l, x := range got {
			if strings.HasPrefix(l, label) {
				v = x
			}
		}
		if !strings.Contains(v, want) {
			t.Errorf("%s = %q, want %q", label, v, want)
		}
	}
	if len(res.Unanswered) != 0 {
		t.Errorf("unanswered: %+v", res.Unanswered)
	}
}

func TestLinkedInPreset(t *testing.T) {
	in := Input{Profile: &profile.Profile{Email: "ana@example.com", Phone: "+55 31 90000-0000"}}
	pre := linkedInPreset(in)
	email := answer.Field{Label: "Endereço de e-mail", Kind: answer.KindSelect, Options: []string{"other@example.com", "ana@example.com"}}
	if a, keep, ok := pre(email, "other@example.com"); !ok || keep || a.Value != "ana@example.com" {
		t.Errorf("email on the list: %+v %v %v", a, keep, ok)
	}
	email.Options = []string{"other@example.com"}
	if a, keep, ok := pre(email, "other@example.com"); !ok || !keep || a.Value != "other@example.com" {
		t.Errorf("email not on the list keeps the account one: %+v %v %v", a, keep, ok)
	}
	code := answer.Field{Label: "Código do país", Kind: answer.KindSelect, Options: []string{"Argentina (+54)", "Brasil (+55)"}}
	if a, keep, ok := pre(code, "Brasil (+55)"); !ok || !keep || a.Value != "Brasil (+55)" {
		t.Errorf("country code: %+v %v %v", a, keep, ok)
	}
	phone := answer.Field{Label: "Número de celular", Kind: answer.KindText}
	if a, keep, ok := pre(phone, "(31) 90000-0000"); !ok || !keep || a.Value != "(31) 90000-0000" {
		t.Errorf("same phone: %+v %v %v", a, keep, ok)
	}
	if a, keep, ok := pre(phone, "11 91234-5678"); !ok || keep || a.Value != "31900000000" {
		t.Errorf("other phone: %+v %v %v", a, keep, ok)
	}
	if _, _, ok := pre(answer.Field{Label: "Years of Go?", Kind: answer.KindText}, ""); ok {
		t.Error("preset answered a question it does not own")
	}
	for in, want := range map[string]string{"+55 16 91234-5678": "16912345678", "(16) 91234-5678": "16912345678", "+1 415 555 0100": "14155550100"} {
		if got := NationalPhone(in); got != want {
			t.Errorf("NationalPhone(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestDryRunResumeNoUpload: a dry run selects a jobpilot resume already on
// LinkedIn and never opens the upload, so the account's list does not grow.
func TestDryRunResumeNoUpload(t *testing.T) {
	b, base := startBrowser(t)
	page := open(t, b, base+"/linkedin-easyapply-contact.html")
	// Two tailored resumes and the default one on the list; the board shows
	// the newest first.
	page.MustEval(`() => {
		const r = Array.from(document.querySelectorAll('[role="radio"][aria-label]'));
		r[3].setAttribute('aria-label', 'Ana-Exemplo-CV-acme.pdf');
		r[6].setAttribute('aria-label', 'Ana-Exemplo-CV-older.pdf');
		r[9].setAttribute('aria-label', 'Ana-Exemplo-CV-Golang.pdf');
		// Uploading would click this button: make the click visible.
		document.querySelector('[data-view-name="upload-document-unify"]').addEventListener('click', () => document.body.setAttribute('data-uploaded', '1'));
	}`)
	pdf := filepath.Join(t.TempDir(), "Ana-Exemplo-CV-newco.pdf")
	if err := os.WriteFile(pdf, []byte("%PDF-1.4"), 0o600); err != nil {
		t.Fatal(err)
	}
	in := Input{Profile: &profile.Profile{Name: "Ana Exemplo"}, ResumePDF: pdf, DryRun: true}
	var res Result
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if err := chooseResume(ctx, page, in, &res); err != nil {
		t.Fatal(err)
	}
	if len(res.Filled) != 1 || res.Filled[0].Value != "Ana-Exemplo-CV-acme.pdf" || !strings.Contains(res.Filled[0].Source, "dry run") {
		t.Fatalf("resume: %+v", res.Filled)
	}
	if v, _ := page.MustElement("body").Attribute("data-uploaded"); v != nil {
		t.Error("the dry run clicked the upload button")
	}
}

func TestExistingResume(t *testing.T) {
	cards := []resumeCard{{Name: "Resume_A.pdf", Checked: true}, {Name: "Ana-Exemplo-CVs.pdf"}, {Name: "my-cv.pdf"}, {Name: "Ana-Exemplo-CV.docx"}}
	in := Input{Profile: &profile.Profile{Name: "Ana Maria Exemplo"}}
	if i, _ := existingResume(cards, in); i != 3 {
		t.Errorf("jobpilot resume: %d, want 3", i)
	}
	in = Input{Profile: &profile.Profile{Name: "Ana Exemplo"}, ResumeDefault: "C:/docs/my-cv.pdf"}
	cards[3].Name = "other.docx"
	if i, why := existingResume(cards, in); i != 2 || !strings.Contains(why, "default") {
		t.Errorf("default resume: %d %q, want 2", i, why)
	}
	in.ResumeDefault = ""
	if i, _ := existingResume(cards, in); i != -1 {
		t.Errorf("none of ours: %d, want -1", i)
	}
}

// TestEasyApplyUploadBox: a required upload box that is not the resume
// picker and a salary question in another currency are left for the user;
// the rest of the page is answered.
func TestEasyApplyUploadBox(t *testing.T) {
	b, base := startBrowser(t)
	p, a := examples(t)
	page := open(t, b, base+"/linkedin-easyapply-upload.html")
	fields, err := Discover(page, FormSpec{Script: linkedinJS})
	if err != nil {
		t.Fatal(err)
	}
	var uploads []string
	for _, f := range fields {
		if f.Kind == answer.KindFile {
			uploads = append(uploads, f.Label)
		}
	}
	if len(uploads) != 1 || uploads[0] != "Please upload a copy of your transcripts." {
		t.Fatalf("upload boxes: %q", uploads)
	}
	in := Input{Profile: p, Answers: a, DryRun: true}
	var res Result
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if err := FillForm(ctx, page, linkedinSpec(in), in, &res); err != nil {
		t.Fatal(err)
	}
	open := map[string]bool{}
	for _, q := range res.Unanswered {
		open[q.Label] = q.Required
	}
	t.Logf("filled: %v unanswered: %v", res.FilledMap(), open)
	for _, want := range []string{"Please upload a copy of your transcripts.", "What is your monthly GROSS salary expectation (in US Dollars)?"} {
		if !open[want] {
			t.Errorf("%q not left as a required question", want)
		}
	}
	got := res.FilledMap()
	if !strings.HasPrefix(got["What is your English level?"], "B1") {
		t.Errorf("English level: %q", got["What is your English level?"])
	}
	if got["Do you have an eligible work authorization to work in Brazil?"] != "Yes" {
		t.Errorf("work authorization: %q", got["Do you have an eligible work authorization to work in Brazil?"])
	}
}

func TestSuggestionQueries(t *testing.T) {
	if q := suggestionQueries("São Paulo, SP, Brazil"); len(q) != 2 || q[1] != "São Paulo" {
		t.Errorf("queries: %q", q)
	}
	if q := suggestionQueries("Remote"); len(q) != 1 {
		t.Errorf("queries: %q", q)
	}
	if i := pickSuggestion("São Paulo, SP, Brazil", []string{"São Paulo de Olivença, Amazonas, Brasil", "São Paulo, São Paulo, Brasil"}); i != 1 {
		t.Errorf("pick: %d", i)
	}
}

// A text box whose counter says "0/20" and "0 de 20 caracteres" takes 20
// characters.
func TestEasyApplyMaxLen(t *testing.T) {
	b, base := startBrowser(t)
	page := open(t, b, base+"/linkedin-easyapply-questions.html")
	fields, err := Discover(page, FormSpec{Script: linkedinJS})
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, f := range fields {
		if f.MaxLen != 0 {
			n++
			if f.MaxLen != 20 || f.Kind != answer.KindText {
				t.Errorf("%s %q: max length %d, want 20", f.Kind, f.Label, f.MaxLen)
			}
		}
	}
	if n != 1 {
		t.Fatalf("%d fields with a limit, want 1", n)
	}
}

// TestEasyApplyRadioText reads the option text of a radio whose <label for>
// is empty and whose text sits in the next div (the options came out as
// ["", ""] and every yes/no question stayed unanswered).
func TestEasyApplyRadioText(t *testing.T) {
	b, base := startBrowser(t)
	page := open(t, b, base+"/linkedin-easyapply-radio.html")
	fields, err := Discover(page, FormSpec{Script: linkedinJS})
	if err != nil {
		t.Fatal(err)
	}
	if len(fields) != 2 {
		t.Fatalf("%d fields: %+v", len(fields), fields)
	}
	for _, f := range fields {
		if f.Kind != answer.KindRadio || !f.Required || strings.Join(f.Options, "|") != "Yes|No" || !strings.HasSuffix(f.Label, "?") {
			t.Errorf("%s %q required=%v options=%q", f.Kind, f.Label, f.Required, f.Options)
		}
	}
}
