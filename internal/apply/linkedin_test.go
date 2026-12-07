package apply

import (
	"context"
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
