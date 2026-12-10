package answer

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/victorcamposr/jobpilot/internal/profile"
)

var (
	brlMark    = regexp.MustCompile(`(?i)(r\$|\bbrl\b|\breais\b)`)
	usdMark    = regexp.MustCompile(`(?i)(us\$|\busd\b|\$)`)
	eurMark    = regexp.MustCompile(`(?i)(€|\beur\b|\beuros?\b)`)
	yearly     = regexp.MustCompile(`(?i)(annual|annually|per year|a year|/ ?y(ea)?r|\byr\b|\bano\b|anual|por ano|/ ?ano)`)
	hourly     = regexp.MustCompile(`(?i)(hour|hora|/ ?h\b|\bhr\b)`)
	brlRangeRe = regexp.MustCompile(`(?i)r\$\s*\d[\d.,]*\s*(k|mil)?\s*(a|-|–|até|ate|to)\s*(r\$)?\s*\d[\d.,]*\s*(k|mil)?(\s*(por|/|per)\s*(m[eê]s|month|ano|year))?`)
)

// hourlyQ is a salary question that wants an hourly rate.
var hourlyQ = regexp.MustCompile(`(?i)(/ ?|\b(por|per|an|da|valor|valor da|taxa) )(hora|hour|hr|h)\b|\bhourly\b|\bhora[ /-]?(pj|homem|trabalhada|t[eé]cnica)\b`)

// monthHours turns a monthly amount into an hourly rate.
const monthHours = 168

// SalaryRange is a range found in a job posting, monthly, in Currency.
type SalaryRange struct {
	Currency string
	Min, Max float64
}

// ParseSalary reads a salary range from a posting's salary line. Yearly
// amounts become monthly (divided by 12). Hourly rates are ignored.
func ParseSalary(s string) (SalaryRange, bool) {
	if strings.TrimSpace(s) == "" || hourly.MatchString(s) {
		return SalaryRange{}, false
	}
	cur := ""
	switch {
	case brlMark.MatchString(s):
		cur = "BRL"
	case eurMark.MatchString(s):
		cur = "EUR"
	case usdMark.MatchString(s):
		cur = "USD"
	}
	ns := Numbers(s)
	var amounts []float64
	for _, n := range ns {
		if n >= 100 { // drop "13th", "40h", "2 years"
			amounts = append(amounts, n)
		}
	}
	if cur == "" || len(amounts) == 0 {
		return SalaryRange{}, false
	}
	r := SalaryRange{Currency: cur, Min: amounts[0], Max: amounts[0]}
	if len(amounts) > 1 {
		r.Max = amounts[1]
	}
	if r.Max < r.Min {
		r.Min, r.Max = r.Max, r.Min
	}
	if yearly.MatchString(s) {
		r.Min, r.Max = r.Min/12, r.Max/12
	}
	return r, true
}

// JobSalary looks for a range in the job's salary line, then for a BRL range
// in the description.
func JobSalary(j Job) (SalaryRange, bool) {
	if r, ok := ParseSalary(j.Salary); ok {
		return r, true
	}
	if m := brlRangeRe.FindString(j.Description); m != "" {
		return ParseSalary(m)
	}
	return SalaryRange{}, false
}

var (
	pjHint  = regexp.MustCompile(`(?i)\b(pj|pessoa jur[ií]dica|contractor|cnpj)\b`)
	cltHint = regexp.MustCompile(`(?i)\b(clt|carteira assinada|efetivo)\b`)
)

// contractFor picks the contract the salary answer refers to: the job's,
// a hint in the question or the description, else the first one the
// candidate accepts.
func contractFor(a *profile.Answers, j Job, question string) string {
	accept := func(c string) bool { return a.AcceptsContract(c) }
	if j.Contract != "" && accept(j.Contract) {
		return j.Contract
	}
	for _, text := range []string{question, j.Description} {
		p, c := pjHint.MatchString(text), cltHint.MatchString(text)
		if p && !c && accept(profile.ContractPJ) {
			return profile.ContractPJ
		}
		if c && !p && accept(profile.ContractCLT) {
			return profile.ContractCLT
		}
	}
	if len(a.Contracts) > 0 {
		return a.Contracts[0]
	}
	return profile.ContractCLT
}

// salaryPlan is what a salary question gets: one target value and the range
// it comes from.
type salaryPlan struct {
	Contract  string
	Currency  string
	Value     int  // the single number
	Min, Max  int  // the range for free text; Min == Max when the job gave one
	Hourly    bool // the amounts are per hour
	FromJob   bool
	JobRange  SalaryRange
	Floor     int
	Requested string
}

func planSalary(a *profile.Answers, j Job, question string) salaryPlan {
	c := contractFor(a, j, question)
	perHour := hourlyQ.MatchString(question)
	if perHour && j.Contract == "" && !cltHint.MatchString(question) && a.AcceptsContract(profile.ContractPJ) {
		c = profile.ContractPJ // an hourly rate is how contractors are paid
	}
	r := a.Salary.Range(c, j.Junior)
	p := salaryPlan{Contract: c, Currency: a.Salary.Currency, Floor: r.Floor,
		Min: r.DefaultMin, Max: r.DefaultMax, Value: roundTo((r.DefaultMin+r.DefaultMax)/2, 100)}
	if jr, ok := JobSalary(j); ok && strings.EqualFold(jr.Currency, a.Salary.Currency) {
		mid := roundTo(int((jr.Min+jr.Max)/2), 100)
		mid = max(mid, r.Floor)
		p.Value, p.Min, p.Max, p.FromJob, p.JobRange = mid, mid, mid, true, jr
	}
	if perHour {
		p.Hourly = true
		for _, v := range []*int{&p.Value, &p.Min, &p.Max, &p.Floor} {
			*v = (*v + monthHours/2) / monthHours
		}
	}
	return p
}

func roundTo(v, step int) int { return (v + step/2) / step * step }

// money formats an amount: "R$ 9.000" in Portuguese, "R$ 9,000" in English.
func money(currency string, v int, l Lang) string {
	sym := currency + " "
	if strings.EqualFold(currency, "BRL") {
		sym = "R$ "
	}
	s := fmt.Sprintf("%d", v)
	var b strings.Builder
	for i, r := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteString(pick(l, ",", "."))
		}
		b.WriteRune(r)
	}
	return sym + b.String()
}

// text writes the plan for a free-text field.
func (p salaryPlan) text(l Lang) string {
	tag := " (" + strings.ToUpper(p.Contract) + ")"
	if p.Hourly {
		return money(p.Currency, p.Value, l) + pick(l, " per hour", " por hora") + tag
	}
	if p.Min == p.Max {
		return money(p.Currency, p.Value, l) + pick(l, " per month", " por mês") + tag
	}
	return money(p.Currency, p.Min, l) + pick(l, " to ", " a ") + money(p.Currency, p.Max, l) + pick(l, " per month", "") + tag
}
