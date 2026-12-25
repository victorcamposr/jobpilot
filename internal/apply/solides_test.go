package apply

import (
	"slices"
	"strings"
	"testing"
)

func TestSolidesVacancy(t *testing.T) {
	for in, want := range map[string]string{
		"https://initech.vagas.solides.com.br/vaga/101?origem=board": "101",
		"https://Initech.vagas.solides.com.br/vaga/101/":             "101",
		"https://initech.vagas.solides.com.br/":                      "",
		"https://perfil.vagas.solides.com.br/vaga/101":               "",
		"https://auth.vagas.solides.com.br/sign-in":                  "",
		"https://vagas.solides.com.br/vaga/101":                      "",
		"https://initech.vagas.solides.com.br.evil.example/vaga/101": "",
	} {
		got, ok := solidesVacancy(in)
		if got != want || ok != (want != "") {
			t.Errorf("solidesVacancy(%q) = %q, %v; want %q", in, got, ok, want)
		}
	}
	if a, ok := For("https://initech.vagas.solides.com.br/vaga/101"); !ok || a.Name() != "solides" {
		t.Errorf("For: got %v, %v; want solides", a, ok)
	}
}

// TestSolidesFixtures reads the job data and the resume check of the two
// pages: one resume complete for the job, one with required fields empty.
func TestSolidesFixtures(t *testing.T) {
	b, base := startBrowser(t)
	cases := []struct {
		file     string
		complete bool
		missing  []string
		closed   bool
		note     []string
	}{
		{"solides-complete.html", true, nil, false, []string{"resume complete", "Inglês (Avançado)", "1 elimination question"}},
		{"solides-missing.html", false, []string{"Link do Facebook", "Link do Instagram"}, true, []string{"misses Link do Facebook, Link do Instagram"}},
	}
	for _, c := range cases {
		page := open(t, b, base+"/"+c.file)
		var post *solidesPosting
		if err := evalInto(page, solidesPostingJS, &post); err != nil || post == nil {
			t.Fatalf("%s: posting: %v, %v", c.file, post, err)
		}
		if post.closed() != c.closed {
			t.Errorf("%s: closed = %v", c.file, post.closed())
		}
		var check solidesCheck
		if err := evalInto(page, solidesCheckJS, &check); err != nil {
			t.Fatal(err)
		}
		done, err := check.complete()
		if err != nil || done != c.complete || !slices.Equal(check.Missing, c.missing) {
			t.Errorf("%s: complete = %v, missing = %q, err = %v", c.file, done, check.Missing, err)
		}
		note := solidesNote(solidesResume("101", "review"), check.Missing, post.asks())
		for _, w := range append(c.note, "vacancyId=101&applicationSource=default&aba=review") {
			if !strings.Contains(note, w) {
				t.Errorf("%s: note %q lacks %q", c.file, note, w)
			}
		}
	}
}

// A page that changed must not read as a complete resume.
func TestSolidesCheckUnreadable(t *testing.T) {
	for _, c := range []solidesCheck{{}, {Shown: true, Heading: "Campos obrigatórios faltando"}, {Shown: true}} {
		if done, err := c.complete(); done || err == nil {
			t.Errorf("%+v: complete = %v, err = %v; want an error", c, done, err)
		}
	}
}
