package profile

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// Contract types accepted in answers.yaml.
const (
	ContractCLT = "clt"
	ContractPJ  = "pj"
)

// Answers holds the standard replies to application form questions.
type Answers struct {
	Contracts               []string `yaml:"contracts"`
	Salary                  Salary   `yaml:"salary"`
	NoticePeriodDays        int      `yaml:"notice_period_days"`
	YearsGo                 float64  `yaml:"years_go"`
	YearsBackend            float64  `yaml:"years_backend"`
	WorkAuthorizationBrazil bool     `yaml:"work_authorization_brazil"`
	EnglishLevel            string   `yaml:"english_level"`
	International           bool     `yaml:"international"`
	// CPF is the Brazilian taxpayer number some forms require (optional).
	CPF    string         `yaml:"cpf"`
	Custom []CustomAnswer `yaml:"custom"`
}

type Salary struct {
	Currency string      `yaml:"currency"`
	CLT      SalaryRange `yaml:"clt"`
	PJ       SalaryRange `yaml:"pj"`
	// Junior replaces the ranges above on a job that asks for a junior
	// (optional; a contract left out keeps the range above).
	Junior JuniorSalary `yaml:"junior"`
}

// JuniorSalary holds the ranges for junior jobs.
type JuniorSalary struct {
	CLT SalaryRange `yaml:"clt"`
	PJ  SalaryRange `yaml:"pj"`
}

// Range returns the range for a contract, the junior one when the job is
// junior and there is one.
func (s Salary) Range(contract string, junior bool) SalaryRange {
	r, j := s.CLT, s.Junior.CLT
	if contract == ContractPJ {
		r, j = s.PJ, s.Junior.PJ
	}
	if junior && j != (SalaryRange{}) {
		return j
	}
	return r
}

// SalaryRange is a monthly amount in Salary.Currency. Floor is the lowest
// value jobpilot may ever answer; the defaults are used when the job shows no
// range.
type SalaryRange struct {
	Floor      int `yaml:"floor"`
	DefaultMin int `yaml:"default_min"`
	DefaultMax int `yaml:"default_max"`
}

// CustomAnswer answers any form question whose text matches Match.
type CustomAnswer struct {
	Match  string `yaml:"match"`
	Answer string `yaml:"answer"`

	re *regexp.Regexp
}

// AcceptsContract reports whether the candidate accepts the contract type.
func (a *Answers) AcceptsContract(c string) bool {
	for _, x := range a.Contracts {
		if x == c {
			return true
		}
	}
	return false
}

// Lookup returns the first custom answer whose pattern matches the question.
func (a *Answers) Lookup(question string) (string, bool) {
	all := a.LookupAll(question)
	if len(all) == 0 {
		return "", false
	}
	return all[0], true
}

// LookupAll returns the answers of every custom entry whose pattern
// matches, in file order: a broad pattern ("current employer") may match a
// question another entry answers ("restrictions with your current
// employer"), and only the field's options tell which one fits.
func (a *Answers) LookupAll(question string) []string {
	var out []string
	for _, c := range a.Custom {
		if c.re != nil && c.re.MatchString(question) {
			out = append(out, c.Answer)
		}
	}
	return out
}

// Validate checks the answers and compiles the custom patterns.
func (a *Answers) Validate() error {
	var errs []error
	bad := func(format string, args ...any) { errs = append(errs, fmt.Errorf(format, args...)) }

	if len(a.Contracts) == 0 {
		bad("contracts: list at least one of clt, pj")
	}
	for _, c := range a.Contracts {
		if c != ContractCLT && c != ContractPJ {
			bad("contracts: %q is not clt or pj", c)
		}
	}
	if a.AcceptsContract(ContractCLT) {
		checkRange(bad, "salary.clt", a.Salary.CLT)
	}
	if a.AcceptsContract(ContractPJ) {
		checkRange(bad, "salary.pj", a.Salary.PJ)
	}
	if r := a.Salary.Junior.CLT; r != (SalaryRange{}) {
		checkRange(bad, "salary.junior.clt", r)
	}
	if r := a.Salary.Junior.PJ; r != (SalaryRange{}) {
		checkRange(bad, "salary.junior.pj", r)
	}
	if len(a.Contracts) > 0 && strings.TrimSpace(a.Salary.Currency) == "" {
		bad("salary.currency is required")
	}
	if a.NoticePeriodDays < 0 || a.YearsGo < 0 || a.YearsBackend < 0 {
		bad("notice_period_days, years_go and years_backend cannot be negative")
	}
	if a.CPF != "" && !ValidCPF(a.CPF) {
		bad("cpf: not a valid CPF (11 digits with matching check digits)")
	}
	for i := range a.Custom {
		c := &a.Custom[i]
		re, err := regexp.Compile(c.Match)
		if err != nil {
			bad("custom[%d]: bad regex %q: %v", i, c.Match, err)
			continue
		}
		if strings.TrimSpace(c.Answer) == "" {
			bad("custom[%d]: answer is empty", i)
		}
		c.re = re
	}
	return errors.Join(errs...)
}

func checkRange(bad func(string, ...any), where string, r SalaryRange) {
	if r.Floor <= 0 {
		bad("%s.floor must be positive", where)
	}
	if r.DefaultMin < r.Floor {
		bad("%s.default_min is below the floor", where)
	}
	if r.DefaultMax < r.DefaultMin {
		bad("%s.default_max is below default_min", where)
	}
}

// LoadAnswers reads and validates an answers file.
func LoadAnswers(path string) (*Answers, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var a Answers
	if err := decodeStrict(data, &a); err != nil {
		return nil, fmt.Errorf("%s: %w", filepath.Base(path), err)
	}
	if err := a.Validate(); err != nil {
		return nil, fmt.Errorf("%s: %w", filepath.Base(path), err)
	}
	return &a, nil
}

// Home returns the data directory: JOBPILOT_HOME, or ~/.jobpilot.
func Home() (string, error) {
	if h := os.Getenv("JOBPILOT_HOME"); h != "" {
		return h, nil
	}
	u, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("JOBPILOT_HOME is not set and the home directory is unknown: %w", err)
	}
	return filepath.Join(u, ".jobpilot"), nil
}

// Load reads profile.yaml and answers.yaml from the data directory.
func Load(dir string) (*Profile, *Answers, error) {
	p, err := LoadProfile(filepath.Join(dir, "profile.yaml"))
	if err != nil {
		return nil, nil, err
	}
	a, err := LoadAnswers(filepath.Join(dir, "answers.yaml"))
	if err != nil {
		return nil, nil, err
	}
	return p, a, nil
}
