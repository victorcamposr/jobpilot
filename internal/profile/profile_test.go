package profile

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestExamplesLoad(t *testing.T) {
	p, a, err := Load(filepath.Join("..", "..", "examples"))
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Facts()) == 0 || len(p.Skills) == 0 {
		t.Fatalf("example profile is empty: %+v", p)
	}
	if s, ok := p.Skill("golang"); !ok || s.Name != "Go" || s.Evidence != EvidenceWork {
		t.Fatalf("alias lookup: %+v %v", s, ok)
	}
	if s, ok := p.Skill("Microsserviços"); !ok || s.Label("pt") != "Microsserviços" || s.Label("en") != "Microservices" {
		t.Fatalf("label lookup: %+v %v", s, ok)
	}
	if e := p.Education[0]; e.CourseEN == "" || e.StatusEN == "" {
		t.Fatalf("example education has no English fields: %+v", e)
	}
	if l := p.Languages[0]; l.NameEN == "" || l.LevelEN == "" {
		t.Fatalf("example language has no English fields: %+v", l)
	}
	if !a.AcceptsContract(ContractPJ) {
		t.Fatal("example answers should accept pj")
	}
	if got, ok := a.Lookup("How did you hear about us?"); !ok || got != "Job board" {
		t.Fatalf("custom answer: %q %v", got, ok)
	}
}

func validProfile() Profile {
	return Profile{
		Name: "Test",
		Skills: []Skill{
			{Name: "Go", Aliases: []string{"Golang"}, Evidence: EvidenceWork},
			{Name: "Kafka", Evidence: EvidenceStudying},
		},
		Experience: []Experience{{
			ID: "e1", Company: "C", Title: "T", Start: "2020-01", End: "2021-12",
			Facts: []Fact{{ID: "f1", Text: "did a thing", Skills: []string{"golang"}}},
		}},
		Projects: []Project{{
			ID: "p1", Name: "P", Start: "2022-05",
			Facts: []Fact{{ID: "f2", Text: "built", Skills: []string{"Go", "KAFKA"}}},
		}},
		Summary: []string{"f1"},
	}
}

func TestProfileValidate(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*Profile)
		want   string // substring of the error, "" for valid
	}{
		{"valid", func(*Profile) {}, ""},
		{"duplicate fact id across sections", func(p *Profile) { p.Projects[0].Facts[0].ID = "f1" }, `fact id "f1" already used`},
		{"bad evidence", func(p *Profile) { p.Skills[1].Evidence = "hobby" }, `evidence "hobby"`},
		{"empty evidence", func(p *Profile) { p.Skills[1].Evidence = "" }, `evidence ""`},
		{"unknown fact skill", func(p *Profile) { p.Experience[0].Facts[0].Skills = []string{"Rust"} }, `skill "Rust" is not in skills`},
		{"alias match is case-insensitive", func(p *Profile) { p.Experience[0].Facts[0].Skills = []string{"GOLANG"} }, ""},
		{"alias owned by two skills", func(p *Profile) { p.Skills[1].Aliases = []string{"golang"} }, `already belongs to skill "Go"`},
		{"label owned by another skill", func(p *Profile) { p.Skills[1].LabelPT = "Golang" }, `term "Golang" already belongs to skill "Go"`},
		{"label equal to own alias", func(p *Profile) { p.Skills[0].LabelEN = "golang" }, ""},
		{"fact cites a label", func(p *Profile) {
			p.Skills[1].LabelPT = "Mensageria"
			p.Experience[0].Facts[0].Skills = []string{"mensageria"}
		}, ""},
		{"summary cites missing fact", func(p *Profile) { p.Summary = []string{"nope"} }, `summary: fact "nope"`},
		{"bad month", func(p *Profile) { p.Experience[0].Start = "2020-13" }, "not YYYY-MM"},
		{"end before start", func(p *Profile) { p.Experience[0].End = "2019-01" }, "before start"},
		{"missing name", func(p *Profile) { p.Name = "" }, "name is required"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := validProfile()
			tc.mutate(&p)
			err := p.Validate()
			if tc.want == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error %v, want %q", err, tc.want)
			}
		})
	}
}

func TestSkillLabel(t *testing.T) {
	s := Skill{Name: "Message queues", Aliases: []string{"mensageria", "filas"}, LabelPT: "Mensageria", LabelEN: "Message queues"}
	if got := s.Label("pt"); got != "Mensageria" {
		t.Errorf("Label(pt) = %q", got)
	}
	if got := s.Label("en"); got != "Message queues" {
		t.Errorf("Label(en) = %q", got)
	}
	if got := (Skill{Name: "Docker"}).Label("pt"); got != "Docker" {
		t.Errorf("Label without labels = %q", got)
	}
	// Labels count as terms, each spelling once.
	if got := strings.Join(s.Terms(), "|"); got != "Message queues|mensageria|filas" {
		t.Errorf("Terms() = %q", got)
	}
	s.LabelPT = "Filas de mensagens"
	if got := strings.Join(s.Terms(), "|"); got != "Message queues|mensageria|filas|Filas de mensagens" {
		t.Errorf("Terms() = %q", got)
	}
}

func TestAnswersValidate(t *testing.T) {
	base := func() Answers {
		return Answers{
			Contracts: []string{"clt"},
			Salary:    Salary{Currency: "BRL", CLT: SalaryRange{Floor: 10, DefaultMin: 12, DefaultMax: 15}},
			Custom:    []CustomAnswer{{Match: "(?i)visa", Answer: "no"}},
		}
	}
	cases := []struct {
		name   string
		mutate func(*Answers)
		want   string
	}{
		{"valid", func(*Answers) {}, ""},
		{"bad contract", func(a *Answers) { a.Contracts = []string{"freelance"} }, `"freelance" is not clt or pj`},
		{"no contracts", func(a *Answers) { a.Contracts = nil }, "at least one"},
		{"default below floor", func(a *Answers) { a.Salary.CLT.DefaultMin = 5 }, "below the floor"},
		{"pj range only checked when pj accepted", func(a *Answers) { a.Salary.PJ = SalaryRange{} }, ""},
		{"pj range checked", func(a *Answers) { a.Contracts = []string{"clt", "pj"} }, "salary.pj.floor"},
		{"bad regex", func(a *Answers) { a.Custom[0].Match = "(" }, "bad regex"},
		{"negative years", func(a *Answers) { a.YearsGo = -1 }, "negative"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a := base()
			tc.mutate(&a)
			err := a.Validate()
			if tc.want == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error %v, want %q", err, tc.want)
			}
		})
	}
}

func TestUnknownFieldIsAnError(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "answers.yaml")
	data := "contracts: [pj]\nsalary: {currency: BRL, pj: {floor: 1, default_min: 1, default_max: 2}}\nyears_golang: 3\n"
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadAnswers(path); err == nil || !strings.Contains(err.Error(), "years_golang") {
		t.Fatalf("want unknown field error, got %v", err)
	}
}

func TestHome(t *testing.T) {
	t.Setenv("JOBPILOT_HOME", "/data/jp")
	if h, _ := Home(); h != "/data/jp" {
		t.Fatalf("Home() = %q", h)
	}
	t.Setenv("JOBPILOT_HOME", "")
	if h, err := Home(); err != nil || filepath.Base(h) != ".jobpilot" {
		t.Fatalf("Home() = %q, %v", h, err)
	}
}
