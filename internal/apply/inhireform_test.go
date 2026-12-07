package apply

import (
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
