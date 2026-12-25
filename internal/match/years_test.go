package match

import (
	"strings"
	"testing"

	"github.com/victorcamposr/jobpilot/internal/source"
)

func TestYearsAsked(t *testing.T) {
	for desc, want := range map[string]int{
		"Experiência sólida (5+ anos) com TypeScript":                       5,
		"Mínimo de 3 anos de experiência com Go":                            3,
		"De 3 a 5 anos de experiência em back-end":                          3,
		"1 a 3 anos de experiência com Node.js":                             1,
		"Pelo menos cinco anos de atuação com APIs":                         5,
		"At least 8 years of professional experience":                       8,
		"7+ years of backend engineering, building services":                7,
		"5 ou mais anos de experiência com microsserviços":                  5,
		"Más de 4 años de experiencia en desarrollo":                        4,
		"Mais de 6 anos de experiência com Go":                              6,
		"Há 12 anos no mercado, nossa equipe tem experiência em pagamentos": 0,
		"Com 30 anos de experiência em transformação digital":               0,
		"Auxílio creche para filhos de até 6 anos":                          0,
		"Experiência com Go e PostgreSQL":                                   0,
		"Requisitos\nGo\nDiferenciais\n5 anos de experiência com Kafka":     0,
	} {
		if got, ev := yearsAsked(desc); got != want {
			t.Errorf("%q: %d years (%s), want %d", desc, got, ev, want)
		}
	}
}

func TestSeniorWithoutYears(t *testing.T) {
	body := strings.Repeat("Você vai criar serviços em Go com PostgreSQL e filas, em um time pequeno. ", 9)
	open := []Level{LevelMid, LevelSeniorOpen}
	for _, c := range []struct {
		name, title, desc string
		levels            []Level
		want              bool
	}{
		{"no years", "Desenvolvedor Backend Sênior", body, open, true},
		{"specialist, no years", "Especialista Backend Go", body, open, true},
		{"two years", "Desenvolvedor Sênior", body + "\n2 anos de experiência com Go", open, true},
		{"five years", "Desenvolvedor Sênior", body + "\n5+ anos de experiência com Go", open, false},
		{"hybrid", "Desenvolvedor Sênior", body + "\nModelo de trabalho híbrido, em São Paulo", open, false},
		{"days at the office", "Desenvolvedor Sênior", body + "\n2x por semana presencial", open, false},
		{"hybrid is optional", "Desenvolvedor Sênior", body + "\nAtuação 100% remota ou híbrida, você escolhe", open, true},
		{"hybrid cloud", "Desenvolvedor Sênior", body + "\nAmbiente de cloud híbrida", open, true},
		{"cut description", "Desenvolvedor Sênior", body[:200], open, false},
		{"ends cut", "Desenvolvedor Sênior", body + "Experiência em...", open, false},
		{"above senior", "Staff Engineer Sênior", body, open, false},
		{"setting off", "Desenvolvedor Backend Sênior", body, DefaultLevels, false},
	} {
		if got, why := levelOK(source.Job{Title: c.title, Description: c.desc}, c.levels); got != c.want {
			t.Errorf("%s: %v (%s), want %v", c.name, got, why, c.want)
		}
	}
}
