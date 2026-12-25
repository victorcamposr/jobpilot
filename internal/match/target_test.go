package match

import (
	"strings"
	"testing"

	"github.com/victorcamposr/jobpilot/internal/source"
)

func TestLanguageDemand(t *testing.T) {
	const req = "\nRequisitos\n- Experiência com PostgreSQL\n"
	for _, c := range []struct {
		name string
		job  source.Job
		want demand
	}{
		{"title", source.Job{Title: "Desenvolvedor Backend Golang"}, demandTitle},
		{"tag", source.Job{Title: "Dev", Tags: []string{"Go"}}, demandWork},
		{"requirement", source.Job{Description: "Requisitos\n- Experiência com Go\n"}, demandWork},
		{"no headings", source.Job{Description: "Buscamos quem tenha experiência com Go."}, demandWork},
		{"task", source.Job{Description: "Responsabilidades\n- Desenvolver APIs em Go\n" + req}, demandWork},
		{"in passing", source.Job{Description: "Sobre nós\nNossos times gostam de Go, Kafka e café\n" + req}, demandAside},
		{"nice-to-have", source.Job{Description: req + "Diferenciais\n- Experiência com Go\n"}, demandNice},
		{"nice inline", source.Job{Description: req + "- Conhecimento em Golang é um diferencial\n"}, demandNice},
		{"glued headings", source.Job{Description: "Venha crescer.Responsabilidades e atribuiçõesDesenvolver APIs em Go.Requisitos e qualificaçõesExperiência com SQL.DiferenciaisExperiência com Kafka"}, demandWork},
		{"glued nice-to-have", source.Job{Description: "Requisitos e qualificaçõesExperiência com Java.DiferenciaisExperiência com Go"}, demandNice},
		{"go to market", source.Job{Description: "Da estratégia de Go to Market ao cliente"}, demandNone},
		{"none", source.Job{Title: "Desenvolvedor Java", Description: req}, demandNone},
	} {
		if got, ev := demandFor(c.job, "go", goIn); got != c.want {
			t.Errorf("%s: demand %d (%q), want %d", c.name, got, ev, c.want)
		}
	}
}

func TestAim(t *testing.T) {
	for _, c := range []struct {
		title string
		d     demand
		in    float64
		want  int
	}{
		{"Desenvolvedor Backend Golang Pleno", demandTitle, 44, 64},
		{"SRE (Go)", demandTitle, 60, 74},
		{"Desenvolvedor Backend Pleno", demandWork, 60, 60},
		{"Engenheiro de Software", demandWork, 62, 62},
		{"AI Engineer", demandWork, 62, 62},
		{"Arquiteto(a) de Soluções SAP", demandWork, 84, 38},
		{"Analista Desenvolvedor ADVPL", demandWork, 60, 27},
		{"Site Reliability Engineer Pleno", demandWork, 100, 45},
		{"Desenvolvedor Front-end React", demandWork, 90, 41},
		{"Desenvolvedor React", demandWork, 90, 41},
		{"Desenvolvedor Fullstack React", demandWork, 90, 90},
		{"Desenvolvedor Back-end - Segurança", demandWork, 77, 77},
		{"Desenvolvedor Back End (CRM Sales)", demandWork, 66, 66},
		{"Desenvolvedor Back End SAP", demandWork, 80, 36},
		{"Engenheiro Backend - Java", demandWork, 56, 42},
		{".NET Engineer Pleno", demandWork, 64, 48},
		{"JavaScript Developer", demandWork, 70, 70},
	} {
		f, note := aim(c.in, c.title, c.d)
		if got := roundScore(f); got != c.want {
			t.Errorf("%s: %d (%s), want %d", c.title, got, note, c.want)
		}
	}
}

func TestEvaluateOnlyNiceToHave(t *testing.T) {
	r := testMatcher(t).Evaluate(source.Job{Title: "Desenvolvedor Pleno", Remote: true, Countries: []string{"Brazil"},
		Description: "Requisitos\n- Experiência com PostgreSQL\nDiferenciais\n- Experiência com Go\n"})
	if r.Passed || !strings.Contains(r.Reason, "no Go in the requirements") {
		t.Errorf("passed %v, reason %q", r.Passed, r.Reason)
	}
}
