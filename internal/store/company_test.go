package store

import "testing"

func TestCompanyKey(t *testing.T) {
	same := [][]string{
		{"PO&K", "Poandk", "po and k", "PO & K"},
		{"XP Inc.", "XP"},
		{"Grupo QuintoAndar", "QuintoAndar", "Quinto Andar"},
		{"Stefanini Group", "Stefanini"},
		{"Turing.com", "Turing"},
		{"Lemon.io", "Lemon"},
		{"Ntconsult | Jane Doe", "NTCONSULT"},
		{"Jobgether", "jobgether"},
		{"Itaú Unibanco S.A.", "Itau Unibanco"},
	}
	for _, group := range same {
		want := CompanyKey(group[0])
		if want == "" {
			t.Fatalf("CompanyKey(%q) is empty", group[0])
		}
		for _, name := range group[1:] {
			if got := CompanyKey(name); got != want {
				t.Errorf("CompanyKey(%q) = %q, want %q (as %q)", name, got, want, group[0])
			}
		}
	}
	if got := CompanyKey("PO&K"); got != "poandk" {
		t.Errorf("CompanyKey(PO&K) = %q, want poandk", got)
	}
	if EmployerKey("Jobbol", "Go Developer") == EmployerKey("Jobbol", "Backend Developer") {
		t.Error("two jobs of a board count as one employer")
	}
	if EmployerKey("Jobbol", "Go Developer") != EmployerKey("jobbol", "Go Developer (Remote)") {
		t.Error("the same title on a board counts as two employers")
	}
	if EmployerKey("B&W Labs", "Go Developer") != EmployerKey("BandW Labs Ltda", "Backend Developer") {
		t.Error("two jobs of one employer count as two employers")
	}
	for _, pair := range [][2]string{{"Jobgether", "Jobbol"}, {"Stone", "Stone Co Payments"}, {"Inter", "Intercom"}} {
		if CompanyKey(pair[0]) == CompanyKey(pair[1]) {
			t.Errorf("%q and %q should be two companies", pair[0], pair[1])
		}
	}
}
