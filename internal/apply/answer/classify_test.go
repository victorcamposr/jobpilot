package answer

import "testing"

func TestClassify(t *testing.T) {
	yn := []string{"Yes", "No"}
	cases := []struct {
		label   string
		kind    Kind
		options []string
		want    Category
	}{
		{"I have read and agree to the Privacy Policy", KindCheckbox, nil, CatConsent},
		{"Autorizo o tratamento dos meus dados pessoais conforme a LGPD", KindCheckbox, nil, CatConsent},
		{"Interview Recording Consent", KindRadio, []string{"Yes, I consent to be recorded", "Opt out of recording"}, CatConsent},
		{"Você concorda com a gravação da entrevista?", KindRadio, []string{"Sim", "Não"}, CatConsent},
		{"I accept the Terms of Service", KindCheckbox, []string{"I accept"}, CatConsent},
		{"Send me future job opportunities", KindCheckbox, nil, CatMarketing},
		{"Join our talent community", KindCheckbox, nil, CatMarketing},
		{"Aceito receber comunicações de marketing", KindCheckbox, nil, CatMarketing},
		{"Can we contact you about future job opportunities?", KindRadio, yn, CatMarketing},
		{"Gender", KindSelect, []string{"Male", "Female"}, CatDiversity},
		{"Você é pessoa com deficiência (PcD)?", KindRadio, yn, CatDiversity},
		{"Do you identify as LGBTQIA+?", KindRadio, yn, CatDiversity},
		{"Veteran status", KindSelect, nil, CatDiversity},
		{"Como você se autodeclara?", KindSelect, nil, CatDiversity},
		{"Why do you want to join Acme?", KindTextarea, nil, CatOpenText},
		{"What excites you about this opportunity?", KindTextarea, nil, CatOpenText},
		{"Tell us about yourself", KindTextarea, nil, CatOpenText},
		{"Fale um pouco sobre você", KindTextarea, nil, CatOpenText},
		{"Por que você quer trabalhar aqui?", KindText, nil, CatOpenText},
		{"Cover letter", KindTextarea, nil, CatOpenText},
		{"Cover letter", KindFile, nil, CatNone},
		{"Why do you want to join Acme?", KindRadio, []string{"Salary", "Culture"}, CatNone},
		{"Are you legally authorized to work in Brazil?", KindRadio, yn, CatNone},
		{"Years of experience with Go", KindText, nil, CatNone},
	}
	for _, c := range cases {
		if got := Classify(c.label, c.kind, c.options); got != c.want {
			t.Errorf("%-60q = %q, want %q", c.label, got, c.want)
		}
	}
}

func TestPickAcceptRefuse(t *testing.T) {
	opts := []string{"Não autorizo", "Sim, autorizo"}
	if i := pickAccept(opts); i != 1 {
		t.Errorf("pickAccept = %d", i)
	}
	if i := pickRefuse(opts); i != 0 {
		t.Errorf("pickRefuse = %d", i)
	}
	if i := pickAccept([]string{"Opt out of recording", "Yes, I consent"}); i != 1 {
		t.Errorf("pickAccept recording = %d", i)
	}
}
