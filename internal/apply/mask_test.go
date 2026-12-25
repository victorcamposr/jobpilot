package apply

import "testing"

func TestMasked(t *testing.T) {
	for _, tc := range []struct {
		name, label, value, source, want string
	}{
		{"document", "CPF *", "123.456.789-09", "answers.yaml cpf", "[masked, 14 chars]"},
		{"document in a questionnaire", "Informe seu CPF:", "12345678909", "answers.yaml cpf (questionnaire)", "[masked, 11 chars]"},
		{"e-mail", "Email*", "jane@example.com", "profile", "[masked, 16 chars]"},
		{"phone", "Mobile phone number", "11 91234-5678", "profile phone without +55", "[masked, 13 chars]"},
		{"name", "Nome completo *", "Jane Doe", "answers.yaml custom", "[masked, 8 chars]"},
		{"pay by rule", "Quanto?", "8000", "salary default clt", "[masked, 4 chars]"},
		{"pay by label", "What is your monthly GROSS salary expectation (in USD)?", "3000", "answers.yaml custom", "[masked, 4 chars]"},
		{"last pay", "Qual o seu último/atual salário?", "5000", "answers.yaml custom (questionnaire)", "[masked, 4 chars]"},
		{"birth date", "Data de nascimento: (dia/mês/ano)", "01/02/1990", "answers.yaml custom", "[masked, 10 chars]"},
		{"zip code", "CEP *", "01000-000", "answers.yaml custom", "[masked, 9 chars]"},
		{"trait", "Qual é a sua cor ou raça?", "Parda", "answers.yaml custom", "[masked, 5 chars]"},
		{"document inside a sentence", "Anything else?", "My CPF is 123.456.789-09.", "answers.yaml custom", "My CPF is [masked]."},
		{"contact inside a sentence", "Anything else?", "jane@example.com or +55 11 91234-5678", "answers.yaml custom", "[masked] or [masked]"},
		{"pay inside a sentence", "Anything else?", "From R$ 7.500 to R$ 8.500 (CLT)", "answers.yaml custom", "From [masked] to [masked] (CLT)"},
		{"profile link", "Links", "https://www.linkedin.com/in/jane-doe", "answers.yaml custom", "https://www.[masked]"},

		{"yes to a private question", "Você se considera uma pessoa com deficiência?*", "Não", "answers.yaml custom", "Não"},
		{"resume", "Resume/CV*", "file resume.pdf", "resume", "file resume.pdf"},
		{"level", "What is your English level?", "Basic", "english_level", "Basic"},
		{"years", "How many years with Go?", "2", "years from profile experience", "2"},
		{"company name", "Current company", "Acme", "answers.yaml custom", "Acme"},
		{"code already hidden", "e-mail code", "******", "mailbox", "******"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := (Filled{Label: tc.label, Value: tc.value, Source: tc.source}).Masked(); got != tc.want {
				t.Errorf("Masked() = %q, want %q", got, tc.want)
			}
		})
	}
}
