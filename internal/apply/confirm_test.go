package apply

import "testing"

func TestConfirmText(t *testing.T) {
	for _, s := range []string{
		"Your application was successfully submitted.",
		"Thank you for applying to GitLab!",
		"Sua aplicação foi recebida",
		"inscricao feita com sucesso!", // matched after accent folding
	} {
		if !confirmText.MatchString(s) {
			t.Errorf("not a confirmation: %q", s)
		}
	}
	if confirmText.MatchString("Submit Application") {
		t.Error("the submit button is not a confirmation")
	}
}
