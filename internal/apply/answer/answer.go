// Package answer turns an application form question into an answer taken
// from the candidate's profile and answers.yaml: identity and contact fields,
// salary, years of experience per technology, yes/no experience questions,
// notice period, work authorization, English level, demographic questions
// (declined), consent boxes and the cover letter. A question none of these
// rules covers goes to a pluggable Answerer (an LLM later); without one it
// stays unanswered and the application needs input.
package answer

import (
	"context"
	"fmt"
	"math"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/victorcamposr/jobpilot/internal/profile"
)

// Kind is the type of a form control.
type Kind string

const (
	KindText     Kind = "text"
	KindTextarea Kind = "textarea"
	KindEmail    Kind = "email"
	KindTel      Kind = "tel"
	KindURL      Kind = "url"
	KindNumber   Kind = "number"
	KindDate     Kind = "date"
	KindSelect   Kind = "select"
	KindRadio    Kind = "radio"
	KindCheckbox Kind = "checkbox"
	KindCombobox Kind = "combobox" // type to search, then pick
	KindButtons  Kind = "buttons"  // a group of buttons, such as Yes / No
	KindFile     Kind = "file"
)

// Choice reports whether the control picks among options.
func (k Kind) Choice() bool {
	switch k {
	case KindSelect, KindRadio, KindCheckbox, KindButtons:
		return true
	}
	return false
}

// Field is one question of a form.
type Field struct {
	Label    string   `json:"label"`
	Kind     Kind     `json:"kind"`
	Options  []string `json:"options,omitempty"`
	Required bool     `json:"required"`
	Multiple bool     `json:"multiple,omitempty"`
	// Hint holds the control's id, name and placeholder, which tell
	// "first name" from "full name" when the label is just "Nome".
	Hint   string `json:"hint,omitempty"`
	Accept string `json:"accept,omitempty"` // file types of a file input
	// MaxLen is the most characters a text box takes (0: no limit); a
	// longer answer does not fit and is never cut.
	MaxLen int `json:"maxLen,omitempty"`
}

// Answer is what goes into a field.
type Answer struct {
	Value  string   `json:"value,omitempty"`  // text, or the chosen option
	Values []string `json:"values,omitempty"` // several options (checkbox group)
	File   string   `json:"file,omitempty"`   // path for a file input
	Check  bool     `json:"check,omitempty"`  // tick a single checkbox
	Skip   bool     `json:"skip,omitempty"`   // leave the optional field empty on purpose
	Source string   `json:"source"`           // rule that produced it
}

// Display renders the answer for reports.
func (a Answer) Display() string {
	switch {
	case a.Skip:
		return "(left empty)"
	case a.File != "":
		return "file " + a.File
	case len(a.Values) > 0:
		return strings.Join(a.Values, "; ")
	case a.Check:
		return "checked"
	}
	return a.Value
}

// Job is what the answerer needs to know about the posting.
type Job struct {
	ID          int64
	Company     string
	Title       string
	Location    string
	Description string
	Salary      string
	Contract    string
	Junior      bool // asks for a junior: the salary comes from salary.junior
}

// Files are the documents to upload.
type Files struct {
	ResumePDF   string
	ResumeDOCX  string
	CoverLetter string // a text file with a tailored cover letter, if any
}

// Answerer answers what the rules cannot. ok is false when it does not know.
type Answerer interface {
	Answer(ctx context.Context, f Field, job Job) (a Answer, ok bool, err error)
}

// Unknown is the stub Answerer: it never knows.
type Unknown struct{}

func (Unknown) Answer(context.Context, Field, Job) (Answer, bool, error) {
	return Answer{}, false, nil
}

// Resolver answers form fields from the profile.
type Resolver struct {
	Profile  *profile.Profile
	Answers  *profile.Answers
	Job      Job
	Files    Files
	Fallback Answerer
	// PreferDOCX uploads the DOCX resume when the form takes both.
	PreferDOCX bool
	Now        func() time.Time

	instructions []Instruction
	instrDone    bool
}

func (r *Resolver) now() time.Time {
	if r.Now != nil {
		return r.Now()
	}
	return time.Now()
}

// Instructions returns the hidden applicant instructions of the job.
func (r *Resolver) Instructions() []Instruction {
	if !r.instrDone {
		r.instructions = FindInstructions(r.Job.Description)
		r.instrDone = true
	}
	return r.instructions
}

// Resolve answers one field. ok is false when the field stays unanswered.
func (r *Resolver) Resolve(ctx context.Context, f Field) (Answer, bool, error) {
	q := questionText(Fold(f.Label))
	l := DetectLang(f.Label)
	// "If yes, ..." follow-ups of a question answered no stay empty.
	if !f.Required && followUpQ.MatchString(q) {
		return Answer{Skip: true, Source: "follow-up of another question"}, true, nil
	}
	// An upload takes a file we have (resume, cover letter) or nothing: no
	// text rule and no fallback writes into it.
	if f.Kind == KindFile {
		a, ok := r.file(f, q, l)
		if ok {
			a, ok = fit(f, a)
		}
		return a, ok, nil
	}
	if r.roleCountryUnknown(q) {
		return Answer{}, false, nil
	}
	for _, rule := range []func(Field, string, Lang) (Answer, bool){
		r.file, r.custom, r.policy, r.identity, r.employer, r.salary, r.contractType, r.years, r.experience,
		r.notice, r.authorization, r.remote, r.english, r.portuguese, r.referral, r.coverLetter, r.freeText,
	} {
		if a, ok := rule(f, q, l); ok {
			if a, ok = fit(f, a); ok {
				return a, true, nil
			}
		}
	}
	if r.Fallback != nil {
		a, ok, err := r.Fallback.Answer(ctx, f, r.Job)
		if err != nil {
			return Answer{}, false, err
		}
		if ok {
			if a.Source == "" {
				a.Source = "fallback"
			}
			if a, ok = fit(f, a); ok {
				return a, true, nil
			}
		}
	}
	// A cover letter box nobody could write for gets the short note built
	// from the contact data.
	if r.isCoverLetter(f, q) {
		return Answer{Value: r.CoverLetter(), Source: "cover letter"}, true, nil
	}
	return Answer{}, false, nil
}

// fit maps an answer onto the field's options; false when it cannot.
func fit(f Field, a Answer) (Answer, bool) {
	if a.Skip {
		if f.Required {
			return Answer{}, false
		}
		return a, true
	}
	if a.File != "" || a.Check || len(a.Values) > 0 {
		return a, true
	}
	if f.Kind == KindNumber {
		if _, err := strconv.ParseFloat(strings.TrimSpace(a.Value), 64); err != nil {
			return Answer{}, false
		}
	}
	if (f.Kind.Choice() || f.Kind == KindCombobox) && len(f.Options) > 0 {
		i := PickOption(a.Value, f.Options)
		if i < 0 {
			return Answer{}, false
		}
		a.Value = f.Options[i]
		if f.Kind == KindCheckbox {
			a.Values = []string{a.Value}
		}
	}
	if f.MaxLen > 0 && utf8.RuneCountInString(a.Value) > f.MaxLen {
		return Answer{}, false
	}
	return a, a.Value != "" || len(a.Values) > 0
}

// --- rules -----------------------------------------------------------------

var (
	resumeQ = regexp.MustCompile(`\b(resume|cv|curriculo|curriculum)\b`)
	coverQ  = regexp.MustCompile(`\b(cover letter|carta de apresentacao|motivation letter|carta)\b`)
)

func (r *Resolver) file(f Field, q string, _ Lang) (Answer, bool) {
	if f.Kind != KindFile {
		return Answer{}, false
	}
	hint := Fold(f.Hint)
	switch {
	case coverQ.MatchString(q) || strings.Contains(hint, "cover"):
		return Answer{Skip: true, Source: "cover letter file (none)"}, true
	case resumeQ.MatchString(q) || strings.Contains(hint, "resume") || q == "" || q == "attach" || q == "anexar":
		pdf, docx := exists(r.Files.ResumePDF), exists(r.Files.ResumeDOCX)
		acc := strings.ToLower(f.Accept)
		takesPDF := acc == "" || strings.Contains(acc, "pdf")
		takesDOCX := acc == "" || strings.Contains(acc, "doc")
		switch {
		case docx && takesDOCX && (r.PreferDOCX || !pdf || !takesPDF):
			return Answer{File: r.Files.ResumeDOCX, Source: "resume"}, true
		case pdf && takesPDF:
			return Answer{File: r.Files.ResumePDF, Source: "resume"}, true
		}
	}
	return Answer{}, false
}

func exists(p string) bool {
	if p == "" {
		return false
	}
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
}

func (r *Resolver) custom(f Field, q string, _ Lang) (Answer, bool) {
	if r.Answers == nil || f.Kind == KindFile {
		return Answer{}, false
	}
	// The first matching entry whose answer fits the field's options wins.
	all := append(r.Answers.LookupAll(f.Label), r.Answers.LookupAll(q)...)
	for _, v := range all {
		if a, ok := fit(f, Answer{Value: v, Source: "answers.yaml custom"}); ok {
			return a, true
		}
	}
	return Answer{}, false
}

var (
	firstNameQ  = regexp.MustCompile(`^(legal |preferred )?first name|^given name|^primeiro nome|^nome \(primeiro\)|^first$`)
	lastNameQ   = regexp.MustCompile(`^(legal )?(last name|surname|family name)|^sobrenome|^ultimo nome|^last$`)
	fullNameQ   = regexp.MustCompile(`^(your )?(full |legal |complete )?name$|^(your )?full name|^nome completo|^nome$|^seu nome|^nome e sobrenome|^name \(|^candidate name|^(your )?first (name )?(and|&) last name`)
	preferredQ  = regexp.MustCompile(`preferred name|nome social|nickname|apelido|pronoun|pronome`)
	emailQ      = regexp.MustCompile(`^(your |seu )?e-?mail( address)?( \(.*\))?$|^email address|^endereco de e-?mail|^e-?mail (pessoal|de contato)`)
	referrerQ   = regexp.MustCompile(`indic|refer|recrutador|recruiter|manager|gestor|colleague|colega|friend|amigo`)
	phoneQ      = regexp.MustCompile(`\b(phone|telephone|telefone|telefono|celular|whatsapp|mobile|telemovel)\b`)
	phoneCodeQ  = regexp.MustCompile(`phone code|country code|calling code|codigo (do pais|de pais|internacional)|\bddi\b`)
	countryQ    = regexp.MustCompile(`^(country|pais)( of residence| de residencia| where you live| onde mora)?$|which country|em qual pais|em que pais|country of residence|pais de residencia`)
	locationQ   = regexp.MustCompile(`\b(location|localizacao|cidade|city|where are you (currently )?(based|located)|onde (voce )?(mora|reside)|current location|cidade e estado|city and state|endereco|address|residence|residencia)\b`)
	linkedinQ   = regexp.MustCompile(`linked ?in`)
	githubQ     = regexp.MustCompile(`git ?hub`)
	websiteQ    = regexp.MustCompile(`\b(portfolio|website|web site|personal site|site pessoal|blog|other url|outro link|^url$|links?$)`)
	twitterQ    = regexp.MustCompile(`twitter|\bx\.com|instagram|facebook|dribbble|behance|stack ?overflow`)
	companyQ    = regexp.MustCompile(`current (company|employer)|where are you (currently )?working|onde (voce )?trabalha( atualmente)?|empresa atual|^company$|^empresa$|^org(anization)?$|most recent (company|employer)|ultima empresa|empregador atual`)
	titleQ      = regexp.MustCompile(`current (job )?title|current (role|position)|cargo atual|^title$|^job title|^cargo$|^headline|^current or most recent (job )?title|most recent (job )?title`)
	hearAboutQ  = regexp.MustCompile(`how did you hear|como (voce )?(ficou sabendo|conheceu|soube)|where did you (hear|find|see)|onde (voce )?(viu|encontrou)`)
	cpfQ        = regexp.MustCompile(`\bcpf\b|cadastro de pessoa fisica`)
	digitsOnlyQ = regexp.MustCompile(`(somente|apenas|so) (os )?numeros|only (numbers|digits)|sem (pontos|pontuacao|tracos)|without (dots|dashes|punctuation)`)
	whyQ        = regexp.MustCompile(`^(why|por que|porque|o que te|what (excites|motivates|interests|attracts))`)
)

func (r *Resolver) identity(f Field, q string, l Lang) (Answer, bool) {
	p := r.Profile
	if p == nil {
		return Answer{}, false
	}
	hint := Fold(f.Hint)
	src := func(v string) (Answer, bool) { return Answer{Value: v, Source: "profile"}, v != "" }
	first, last := splitName(p.Name)
	switch {
	case whyQ.MatchString(q) || hearAboutQ.MatchString(q):
		return Answer{}, false
	case cpfQ.MatchString(q):
		if r.Answers == nil || r.Answers.CPF == "" {
			return Answer{}, false
		}
		if digitsOnlyQ.MatchString(q) || digitsOnlyQ.MatchString(hint) {
			return Answer{Value: profile.CPFDigits(r.Answers.CPF), Source: "answers.yaml cpf"}, true
		}
		return Answer{Value: profile.FormatCPF(r.Answers.CPF), Source: "answers.yaml cpf"}, true
	case preferredQ.MatchString(q):
		return Answer{Skip: true, Source: "optional"}, true
	case firstNameQ.MatchString(q) || (q == "nome" && regexp.MustCompile(`first|given`).MatchString(hint)):
		return src(first)
	case lastNameQ.MatchString(q):
		return src(last)
	case fullNameQ.MatchString(q):
		return src(p.Name)
	case phoneCodeQ.MatchString(q):
		return src(pick(l, "Brazil", "Brasil"))
	case emailQ.MatchString(q) || (f.Kind == KindEmail && !referrerQ.MatchString(q)):
		if referrerQ.MatchString(q) {
			return Answer{}, false
		}
		return src(p.Email)
	case phoneQ.MatchString(q) && !countryQ.MatchString(q):
		return src(p.Phone)
	case countryQ.MatchString(q):
		return src(pick(l, "Brazil", "Brasil"))
	case linkedinQ.MatchString(q):
		return src(withScheme(p.LinkedIn))
	case githubQ.MatchString(q):
		return src(withScheme(p.GitHub))
	case twitterQ.MatchString(q):
		return Answer{Skip: true, Source: "optional"}, true
	case websiteQ.MatchString(q):
		return src(withScheme(p.GitHub))
	case companyQ.MatchString(q):
		if e, ok := current(p); ok {
			return src(e.Company)
		}
	case titleQ.MatchString(q):
		if e, ok := current(p); ok {
			return src(e.Title)
		}
	case locationQ.MatchString(q):
		city := cityOf(p.Location)
		if f.Kind == KindCombobox {
			return src(strings.SplitN(city, ",", 2)[0])
		}
		return src(city + pick(l, ", Brazil", ", Brasil"))
	}
	return Answer{}, false
}

func splitName(full string) (string, string) {
	parts := strings.Fields(full)
	if len(parts) < 2 {
		return full, ""
	}
	return parts[0], strings.Join(parts[1:], " ")
}

func withScheme(u string) string {
	u = strings.TrimSpace(u)
	if u == "" || strings.HasPrefix(u, "http://") || strings.HasPrefix(u, "https://") {
		return u
	}
	return "https://" + u
}

// cityOf drops the parenthetical note of a location: "São Paulo, SP
// (remoto)" -> "São Paulo, SP".
func cityOf(loc string) string {
	if i := strings.Index(loc, "("); i > 0 {
		loc = loc[:i]
	}
	return strings.TrimSpace(strings.TrimRight(strings.TrimSpace(loc), ","))
}

func current(p *profile.Profile) (profile.Experience, bool) {
	for _, e := range p.Experience {
		if e.End == "" {
			return e, true
		}
	}
	if len(p.Experience) > 0 {
		return p.Experience[0], true
	}
	return profile.Experience{}, false
}

var (
	salaryQ        = regexp.MustCompile(`\b(salar|salary|pretensao|remuneracao|compensation|pay expectation|expected pay|desired pay|expectativa salarial|faixa salarial|ctc|rate expectation)`)
	currentSalaryQ = regexp.MustCompile(`(current|present|last)( base| monthly| annual| gross)? (salary|pay|compensation)|(salario|remuneracao)( base| mensal)? (atual|ultimo|anterior)|(ultimo|atual)\W+((ultimo|atual)\W+)?salario|variable|bonus|plr|commission|comissao|stock|equity|benefits|beneficios|do you (currently )?receive|voce (recebe|possui) (atualmente )?`)
)

var (
	usdQ = regexp.MustCompile(`(\bus ?dollars?\b|\bdollars?\b|\bdolar(es)?\b|\busd\b|us\$)`)
	eurQ = regexp.MustCompile(`(\beuros?\b|\beur\b|€)`)
	brlQ = regexp.MustCompile(`(\breais\b|\bbrl\b|r\$)`)
)

// questionCurrency is the currency a salary question names ("" if none).
func questionCurrency(q string) string {
	switch {
	case brlQ.MatchString(q):
		return "BRL"
	case usdQ.MatchString(q):
		return "USD"
	case eurQ.MatchString(q):
		return "EUR"
	}
	return ""
}

func (r *Resolver) salary(f Field, q string, l Lang) (Answer, bool) {
	if r.Answers == nil || !salaryQ.MatchString(q) || currentSalaryQ.MatchString(q) {
		return Answer{}, false
	}
	// The ranges are in one currency: a question asking for another one
	// ("in US Dollars") is left for the user, never converted.
	if c := questionCurrency(q); c != "" && !strings.EqualFold(c, r.Answers.Salary.Currency) {
		return Answer{}, false
	}
	p := planSalary(r.Answers, r.Job, f.Label)
	src := "salary default " + p.Contract
	if p.FromJob {
		src = "salary job range midpoint"
	}
	switch {
	case f.Kind == KindNumber:
		return Answer{Value: strconv.Itoa(p.Value), Source: src}, true
	case f.Kind.Choice() || f.Kind == KindCombobox:
		if i := PickNumber(float64(p.Value), f.Options); i >= 0 {
			return Answer{Value: f.Options[i], Source: src}, true
		}
		return Answer{}, false
	case regexp.MustCompile(`(numer|number|only digits|apenas n|somente n|valor)`).MatchString(q), moneyMask.MatchString(f.Hint),
		f.MaxLen > 0 && utf8.RuneCountInString(p.text(l)) > f.MaxLen:
		// A short box takes one amount, not the range.
		return Answer{Value: strconv.Itoa(p.Value), Source: src}, true
	}
	return Answer{Value: p.text(l), Source: src}, true
}

var (
	yearsTechRes = []*regexp.Regexp{
		regexp.MustCompile(`^(?:how many )?(?:years? (?:of )?)(?:professional |relevant |hands-on |work |working |commercial |practical |industry )?(?:experience|exp\.?) (?:do you have )?(?:with|in|using|on|developing (?:with|in)|working (?:with|in)|writing|building (?:with|in)?) ?(.+?)(?: do you have| have you| \(.*\))?\??$`),
		regexp.MustCompile(`^how (?:many years|long) have you (?:been )?(?:worked|working|used|using|programmed|programming|developed|developing|coded|coding) (?:with|in|on)? ?(.+?)\??$`),
		regexp.MustCompile(`^(.+?) (?:experience )?\(?(?:in )?years\)?\??$`),
		regexp.MustCompile(`^(?:years of (?:experience )?)(.+?)\??$`),
		regexp.MustCompile(`^(?:quantos )?anos de experiencia (?:profissional )?(?:voce (?:tem|possui) )?(?:com|em|utilizando|usando|trabalhando com|desenvolvendo (?:com|em)) ?(.+?)\??$`),
		regexp.MustCompile(`^(?:qual (?:o seu |e o seu |seu )?)?tempo (?:de|total de) experiencia (?:profissional )?(?:com|em|utilizando) (.+?)\??$`),
		regexp.MustCompile(`^ha quanto tempo (?:voce )?(?:trabalha|programa|utiliza|usa|atua|desenvolve) (?:com|em) (.+?)\??$`),
		regexp.MustCompile(`^quantos anos (?:voce )?(?:tem|possui) de experiencia (?:com|em) (.+?)\??$`),
		regexp.MustCompile(`^experiencia (?:com|em) (.+?) \(anos\)$`),
	}
	yearsGenericQ = regexp.MustCompile(`^(?:how many )?years of (?:professional |relevant |total |work |overall )?(?:work )?experience(?: do you have)?(?: in total)?\??$|^(?:quantos )?anos de experiencia(?: profissional)?(?: voce (?:tem|possui))?\??$|^tempo (?:total )?de experiencia(?: profissional)?\??$|^quantos anos de experiencia (?:profissional )?voce (?:tem|possui)\??$|^total years of experience$`)
)

// contractTypeQ asks which contract the candidate wants ("Tipo de contrato":
// CLT / PJ).
var contractTypeQ = regexp.MustCompile(`\b(tipo|regime|modelo|forma|modalidade) de (contrato|contratacao|vinculo)\b|\bcontract type\b|\btype of contract\b|\bpreferred contract\b`)

// contractType picks, among the options, the job's own contract when the
// candidate accepts it, else the first contract of answers.yaml offered.
func (r *Resolver) contractType(f Field, q string, _ Lang) (Answer, bool) {
	if !(f.Kind.Choice() || f.Kind == KindCombobox) || len(f.Options) == 0 || !contractTypeQ.MatchString(q) {
		return Answer{}, false
	}
	want := []string{}
	if c := strings.ToLower(r.Job.Contract); c != "" && slices.ContainsFunc(r.Answers.Contracts, func(x string) bool { return strings.EqualFold(x, c) }) {
		want = append(want, c)
	}
	want = append(want, r.Answers.Contracts...)
	for _, c := range want {
		for _, o := range f.Options {
			if contractOption(o, c) {
				return Answer{Value: o, Source: "contracts (" + strings.ToLower(c) + ")"}, true
			}
		}
	}
	return Answer{}, false
}

var (
	cltOption = regexp.MustCompile(`\bclt\b|carteira assinada`)
	pjOption  = regexp.MustCompile(`\bpj\b|pessoa juridica|contractor`)
)

// contractOption reports whether an option names the contract ("CLT",
// "PJ - Pessoa Jurídica").
func contractOption(option, contract string) bool {
	o := Fold(option)
	switch strings.ToLower(contract) {
	case "clt":
		return cltOption.MatchString(o)
	case "pj":
		return pjOption.MatchString(o)
	}
	return false
}

func (r *Resolver) years(f Field, q string, _ Lang) (Answer, bool) {
	if r.Profile == nil || r.Answers == nil {
		return Answer{}, false
	}
	if !strings.Contains(q, "year") && !strings.Contains(q, "ano") && !strings.Contains(q, "tempo") && !strings.Contains(q, "how long") {
		return Answer{}, false
	}
	n, src := -1, ""
	if role, ok := matchRole(yearsRoleRes, q); ok {
		// Years as a role the profile does not show are 0; a role it may
		// show is left for the fallback.
		if r.roleBacked(role) {
			return Answer{}, false
		}
		n, src = 0, "no such role in the profile ("+role+")"
	} else if yearsGenericQ.MatchString(q) {
		n, src = int(math.Round(r.Answers.YearsBackend)), "years_backend"
	} else {
		for _, re := range yearsTechRes {
			m := re.FindStringSubmatch(q)
			if m == nil {
				continue
			}
			tech := strings.TrimSpace(m[1])
			if genericTech.MatchString(tech) {
				n, src = int(math.Round(r.Answers.YearsBackend)), "years_backend"
				break
			}
			terms, all := splitTech(tech)
			if !r.groundedTerms(q, terms, true) {
				return Answer{}, false
			}
			now := r.now()
			for i, t := range terms {
				y := ProfessionalYears(r.Profile, t, now)
				// years_go is the owner's own count for Go and caps it.
				if isGo(r.Profile, t) && r.Answers.YearsGo > 0 {
					y = int(math.Round(r.Answers.YearsGo))
				}
				switch {
				case i == 0:
					n = y
				case all:
					n = min(n, y)
				default:
					n = max(n, y)
				}
			}
			src = "years from profile experience (" + strings.Join(terms, ", ") + ")"
			break
		}
	}
	if n < 0 {
		return Answer{}, false
	}
	if f.Kind.Choice() || f.Kind == KindCombobox {
		if i := PickNumber(float64(n), f.Options); i >= 0 {
			return Answer{Value: f.Options[i], Source: src}, true
		}
		if len(f.Options) > 0 {
			return Answer{}, false
		}
	}
	return Answer{Value: strconv.Itoa(n), Source: src}, true
}

var experienceRes = []*regexp.Regexp{
	regexp.MustCompile(`^(?:do you have|have you (?:got|had)?|any) ?(?:any )?(?:prior |previous |professional |hands-on |practical |production |solid |strong |real-world |working )?(?:experience|exp|knowledge) (?:with|in|using|on|of|working with|building with|developing (?:with|in)) (.+?)\??$`),
	regexp.MustCompile(`^have you (?:ever )?(?:worked|used|built|developed|programmed|deployed|shipped) (?:with|in|using|on)? ?(.+?)\??$`),
	regexp.MustCompile(`^are you (?:familiar|experienced|proficient|comfortable|skilled) (?:with|in) (.+?)\??$`),
	regexp.MustCompile(`^(?:voce )?(?:possui|tem) (?:alguma |plena |ampla |boa |solida |vasta )?(?:experiencia|conhecimento|vivencia) (?:profissional |pratica |previa |solida )?(?:com|em|utilizando|usando|de) (?:(?:desenvolvimento|programacao) (?:com|em) )?(.+?)\??$`),
	regexp.MustCompile(`^(?:voce )?ja (?:trabalhou|atuou|programou|utilizou|usou|desenvolveu) (?:com|em|utilizando)? ?(.+?)\??$`),
	regexp.MustCompile(`^experiencia (?:com|em) (.+?)\??$`),
	regexp.MustCompile(`^(?:conhecimento|conhecimentos) (?:em|de) (.+?)\??$`),
}

// Questions about experience as a role ("as an accountant"). Group 1 is the
// role.
var (
	experienceRoleRes = []*regexp.Regexp{
		regexp.MustCompile(`^(?:do you have|have you (?:got|had)?|any) ?(?:any )?(?:prior |previous |professional |hands-on |practical |real-world )?(?:work )?(?:experience|exp) (?:working |acting |serving )?as (?:an? )?(.+?)\??$`),
		regexp.MustCompile(`^have you (?:ever )?(?:worked|been employed|served) as (?:an? )?(.+?)\??$`),
		regexp.MustCompile(`^(?:voce )?(?:possui|tem) (?:alguma )?experiencia (?:profissional |previa |pratica )?(?:atuando |trabalhando )?como (.+?)\??$`),
		regexp.MustCompile(`^(?:voce )?ja (?:trabalhou|atuou) como (.+?)\??$`),
		regexp.MustCompile(`^experiencia (?:profissional |previa )?como (.+?)\??$`),
	}
	yearsRoleRes = []*regexp.Regexp{
		regexp.MustCompile(`^(?:how many )?years? (?:of )?(?:professional |relevant |work )?(?:experience|exp\.?) (?:do you have )?(?:working |acting )?as (?:an? )?(.+?)(?: do you have)?\??$`),
		regexp.MustCompile(`^how (?:many years|long) have you (?:worked|been working|been) as (?:an? )?(.+?)\??$`),
		regexp.MustCompile(`^(?:quantos )?anos de experiencia (?:profissional )?(?:voce (?:tem|possui) )?(?:atuando |trabalhando )?como (.+?)\??$`),
		regexp.MustCompile(`^(?:ha quanto tempo|quanto tempo) (?:voce )?(?:trabalha|atua) como (.+?)\??$`),
	}
)

// matchRole returns the role a question asks about. A role with words of a
// work context ("as part of a team") is not a role.
func matchRole(res []*regexp.Regexp, q string) (string, bool) {
	for _, re := range res {
		m := re.FindStringSubmatch(q)
		if m == nil {
			continue
		}
		role := strings.TrimSpace(strings.Trim(m[1], ".,;: "))
		if role == "" || notTech.MatchString(role) || len(strings.Fields(role)) > 4 {
			return "", false
		}
		return role, true
	}
	return "", false
}

// roleBacked splits "accountant or financial analyst" and reports whether
// the profile may back the answer: any of the roles for "or", every one of
// them for "and".
func (r *Resolver) roleBacked(role string) bool {
	terms, all := splitTech(role)
	if len(terms) == 0 {
		return true
	}
	for _, t := range terms {
		b := roleBacked(r.Profile, t)
		if b && !all {
			return true
		}
		if !b && all {
			return false
		}
	}
	return all
}

// groundedTerms decides whether experience with terms can be answered from
// the profile: every term is a profile skill, or a thing the profile says
// nothing about (answered no or 0, never more). A term with words of a work
// context ("startup environment") or one the profile may back without
// listing it as a skill is left for the fallback. With needWord (the loose
// "X (years)" forms), a thing that is not a profile skill also needs a
// question that says "experience" ("age in years" is not about it).
func (r *Resolver) groundedTerms(q string, terms []string, needWord bool) bool {
	if len(terms) == 0 {
		return false
	}
	for _, t := range terms {
		if _, ok := canonical(r.Profile, t); ok {
			continue
		}
		if notTech.MatchString(Fold(t)) || len(strings.Fields(t)) > 6 {
			return false
		}
		if (needWord || len(strings.Fields(t)) > 3) && !asksExperience.MatchString(q) {
			return false
		}
		if backed(r.Profile, t) {
			return false
		}
	}
	return true
}

// experience answers "do you have experience with X?" with yes when the
// profile shows work or project evidence, no when X is only studied or
// absent from the whole profile.
func (r *Resolver) experience(f Field, q string, l Lang) (Answer, bool) {
	if r.Profile == nil {
		return Answer{}, false
	}
	// A free-text field asks for a description, not a yes or no.
	if f.Kind == KindTextarea {
		return Answer{}, false
	}
	if role, ok := matchRole(experienceRoleRes, q); ok {
		if r.roleBacked(role) {
			return Answer{}, false
		}
		return Answer{Value: pick(l, "No", "Não"), Source: "no such role in the profile (" + role + ")"}, true
	}
	for _, re := range experienceRes {
		m := re.FindStringSubmatch(q)
		if m == nil {
			continue
		}
		terms, all := splitTech(m[1])
		if !r.groundedTerms(q, terms, false) {
			return Answer{}, false
		}
		yes := all
		for _, t := range terms {
			has := HasExperience(r.Profile, t)
			if all {
				yes = yes && has
			} else {
				yes = yes || has
			}
		}
		v := pick(l, "No", "Não")
		if yes {
			v = pick(l, "Yes", "Sim")
		}
		return Answer{Value: v, Source: "skill evidence (" + strings.Join(terms, ", ") + ")"}, true
	}
	return Answer{}, false
}

var noticeQ = regexp.MustCompile(`notice period|aviso previo|when (can|could) you start|start date|earliest (possible )?start|available to start|availability to start|how soon|disponibilidade (para|de) (inicio|comecar|ingresso|iniciar)|quando (voce )?(pode|poderia) (comecar|iniciar)|data (de|para) inicio|data de disponibilidade|prazo para (inicio|comecar)`)

func (r *Resolver) notice(f Field, q string, l Lang) (Answer, bool) {
	if r.Answers == nil || !noticeQ.MatchString(q) {
		return Answer{}, false
	}
	days := r.Answers.NoticePeriodDays
	src := "notice_period_days"
	if f.Kind == KindDate {
		return Answer{Value: r.now().AddDate(0, 0, days).Format("2006-01-02"), Source: src}, true
	}
	if f.Kind == KindNumber {
		return Answer{Value: strconv.Itoa(days), Source: src}, true
	}
	if f.Kind.Choice() || f.Kind == KindCombobox {
		for i, o := range f.Options {
			of := Fold(o)
			if days == 0 && regexp.MustCompile(`immediate|imediat|asap|right away|now|agora`).MatchString(of) {
				return Answer{Value: f.Options[i], Source: src}, true
			}
		}
		weeks := float64(days) / 7
		for i, o := range f.Options {
			of := Fold(o)
			iv, ok := ParseInterval(o)
			if !ok {
				continue
			}
			v := float64(days)
			if strings.Contains(of, "week") || strings.Contains(of, "semana") {
				v = weeks
			} else if strings.Contains(of, "month") || strings.Contains(of, "mes") {
				v = float64(days) / 30
			}
			if iv.Contains(v) {
				return Answer{Value: f.Options[i], Source: src}, true
			}
		}
		return Answer{}, false
	}
	if days == 0 {
		return Answer{Value: pick(l, "Immediately", "Imediata"), Source: src}, true
	}
	return Answer{Value: fmt.Sprintf(pick(l, "%d days", "%d dias"), days), Source: src}, true
}

var (
	authQ       = regexp.MustCompile(`(legally )?(authori[sz]ed|eligible|permitted|allowed|able) to work|work authori[sz]ation|right to work|work permit|autorizacao (para|de) trabalh|permissao (para|de) trabalh|autorizado a trabalhar|direito (de|a) trabalhar|elegivel para trabalhar`)
	sponsorQ    = regexp.MustCompile(`sponsor|visa|patrocinio|visto`)
	locatedInQ  = regexp.MustCompile(`^(?:are you|do you) (?:currently )?(?:located|based|living|reside|residing|live) in (.+?)\??$|^(?:voce )?(?:mora|reside|esta localizado|esta baseado|esta) (?:atualmente )?(?:em|no|na) (.+?)\??$`)
	brazilPlace = regexp.MustCompile(`\b(brazil|brasil|br|latam|latin america|america latina|south america|america do sul|the americas|americas|sao paulo|sp)\b`)
	// roleCountryQ asks about "the country where this role is based": the
	// answer follows the job's country, not Brazil.
	roleCountryQ = regexp.MustCompile(`\b(country|pais)\b.{0,40}\b(role|job|position|vaga|posicao|cargo|oportunidade)\b`)
	foreignPlace = regexp.MustCompile(`\b(united states|u\.s\.|us|usa|america|canada|united kingdom|uk|england|europe|european union|eu|germany|portugal|spain|france|netherlands|ireland|mexico|colombia|argentina|chile|peru|uruguay|india|australia|israel|poland|romania)\b`)
)

// jobPlace tells whether the job is in Brazil (or open to Latin America)
// or abroad; both false when its location says neither.
func (r *Resolver) jobPlace() (brazil, foreign bool) {
	loc := Fold(r.Job.Location)
	if brazilPlace.MatchString(loc) {
		return true, false
	}
	return false, foreignPlace.MatchString(loc)
}

// roleCountryUnknown is a work authorization question about the job's
// country when the job does not say where it is: nobody can answer it.
func (r *Resolver) roleCountryUnknown(q string) bool {
	if !roleCountryQ.MatchString(q) || !(authQ.MatchString(q) || sponsorQ.MatchString(q)) {
		return false
	}
	if brazilPlace.MatchString(q) || foreignPlace.MatchString(q) {
		return false
	}
	b, f := r.jobPlace()
	return !b && !f
}

func (r *Resolver) authorization(f Field, q string, l Lang) (Answer, bool) {
	if r.Answers == nil {
		return Answer{}, false
	}
	yes, no := pick(l, "Yes", "Sim"), pick(l, "No", "Não")
	brazil := brazilPlace.MatchString(q)
	foreign := foreignPlace.MatchString(strings.ReplaceAll(q, "united states of america", "united states")) && !brazil
	if !brazil && !foreign && roleCountryQ.MatchString(q) {
		_, foreign = r.jobPlace()
	}
	switch {
	case sponsorQ.MatchString(q) && (strings.Contains(q, "require") || strings.Contains(q, "need") || strings.Contains(q, "precis") || strings.Contains(q, "necessit")):
		if foreign {
			return Answer{Value: yes, Source: "work authorization (needs a visa there)"}, true
		}
		return Answer{Value: no, Source: "work authorization (remote from Brazil)"}, true
	case authQ.MatchString(q):
		if foreign {
			return Answer{Value: no, Source: "work authorization (only Brazil)"}, true
		}
		if r.Answers.WorkAuthorizationBrazil {
			return Answer{Value: yes, Source: "work_authorization_brazil"}, true
		}
		return Answer{Value: no, Source: "work_authorization_brazil"}, true
	}
	if contractorQ.MatchString(q) && (f.Kind.Choice() || f.Kind == KindCombobox || yesNoQ.MatchString(q)) {
		for _, c := range r.Answers.Contracts {
			if strings.EqualFold(c, "pj") {
				return Answer{Value: yes, Source: "contracts (pj)"}, true
			}
		}
		return Answer{Value: no, Source: "contracts (no pj)"}, true
	}
	if m := locatedInQ.FindStringSubmatch(q); m != nil {
		place := m[1] + m[2]
		if brazilPlace.MatchString(place) {
			return Answer{Value: yes, Source: "location"}, true
		}
		if foreignPlace.MatchString(place) {
			return Answer{Value: no, Source: "location"}, true
		}
	}
	return Answer{}, false
}

var (
	// contractorQ asks whether the candidate can work as a contractor who
	// invoices (PJ in Brazil).
	contractorQ = regexp.MustCompile(`sole proprietor|independent contractor|work as an? contractor|issue (?:an? )?invoices?|invoice (?:us|the company|monthly)|(?:aceita|aceitaria|trabalhar|trabalharia|atuar|atuaria|contratacao|modelo|regime) (?:como |via |por |no |em )?(?:modelo |regime |contratacao )?(?:pj|pessoa juridica)\b|emitir notas? fisca|emitir nf\b`)
	yesNoQ      = regexp.MustCompile(`^(?:can|could|are|do|would|will|is|voce|pode|possui|tem|aceita|consegue)\b`)
)

var (
	englishQ      = regexp.MustCompile(`\b(english|ingles)\b`)
	englishYesNoQ = regexp.MustCompile(`^(?:do you|can you|are you|voce) .*(?:speak|fluent|communicate|comfortable|proficient|fala|fluente|comunicar)`)
	strongEnglish = regexp.MustCompile(`fluent|fluente|advanced|avancado|proficient|native|nativo|c1|c2`)
)

var (
	portugueseQ = regexp.MustCompile(`\b(portuguese|portugues)\b`)
	nativeLevel = regexp.MustCompile(`\b(native|nativo|nativa|fluent|fluente|c2|bilingual|bilingue)\b`)
	// nativeOptions: the best option first (native), then fluent.
	nativeOptions = []*regexp.Regexp{
		regexp.MustCompile(`\b(native|nativo|nativa|lingua materna|mother tongue)\b`),
		regexp.MustCompile(`\b(fluent|fluente|bilingual|bilingue|c2|proficient)\b`),
	}
)

// portuguese answers the Portuguese level from profile.languages, only
// when the profile says native or fluent.
func (r *Resolver) portuguese(f Field, q string, l Lang) (Answer, bool) {
	if r.Profile == nil || !portugueseQ.MatchString(q) || englishQ.MatchString(q) {
		return Answer{}, false
	}
	native := false
	for _, lang := range r.Profile.Languages {
		name := Fold(lang.Name + " " + lang.NameEN)
		if portugueseQ.MatchString(name) && nativeLevel.MatchString(Fold(lang.Level+" "+lang.LevelEN)) {
			native = true
		}
	}
	if !native {
		return Answer{}, false
	}
	src := "profile languages (Portuguese, native)"
	if f.Kind.Choice() || f.Kind == KindCombobox {
		for _, re := range nativeOptions {
			for i, o := range f.Options {
				if re.MatchString(Fold(o)) {
					return Answer{Value: f.Options[i], Source: src}, true
				}
			}
		}
	}
	if englishYesNoQ.MatchString(q) || yesNoQ.MatchString(q) {
		return Answer{Value: pick(l, "Yes", "Sim"), Source: src}, true
	}
	if f.Kind.Choice() || f.Kind == KindCombobox {
		return Answer{}, false
	}
	return Answer{Value: pick(l, "Native", "Nativo"), Source: src}, true
}

func (r *Resolver) english(f Field, q string, l Lang) (Answer, bool) {
	if r.Answers == nil || !englishQ.MatchString(q) {
		return Answer{}, false
	}
	level := EnglishLevel(r.Answers.EnglishLevel)
	if level == engUnknown {
		return Answer{}, false
	}
	src := "english_level"
	if englishYesNoQ.MatchString(q) {
		need := engIntermediate
		if strongEnglish.MatchString(q) {
			need = engAdvanced
		}
		if level >= need {
			return Answer{Value: pick(l, "Yes", "Sim"), Source: src}, true
		}
		return Answer{Value: pick(l, "No", "Não"), Source: src}, true
	}
	if f.Kind.Choice() || f.Kind == KindCombobox {
		if i := pickEnglish(level, f.Options); i >= 0 {
			return Answer{Value: f.Options[i], Source: src}, true
		}
		if len(f.Options) > 0 {
			return Answer{}, false
		}
	}
	return Answer{Value: englishText(level, l), Source: src}, true
}

var (
	followUpQ = regexp.MustCompile(`^(if (yes|so|not|no|other|you selected|you checked|any|applicable)|se (sim|nao|positivo|for o caso|outro|voce (selecionou|marcou))|caso (sim|nao|positivo|negativo|tenha (selecionado|marcado))|em caso (afirmativo|positivo|negativo))\b`)
	referralQ = regexp.MustCompile(`(were you referred|referred by|referral|employee referral|foi indicad|e indicacao|voce e indicacao|indicacao de (alguma|algum|um|uma)|alguem (te )?indicou|alguem .{0,60}\bindicou (voce|vc)\b)`)
)

// referral answers no to "were you referred?": a referral comes in through
// a custom answer, never by default.
var (
	// moneyMask is the placeholder of an input that formats a single amount
	// as you type ("R$ 0.000,00"): a range typed into it becomes one number.
	moneyMask = regexp.MustCompile(`(?i)(r\$|us\$|\$|€)\s*0|\b0[.,]000[.,]00\b`)
	// remoteQ asks whether you can work remotely; onSiteQ is a question
	// about the office (hybrid, on site, relocation) that it must not take.
	remoteQ = regexp.MustCompile(`\b(disponibilidade|disponivel|available|availability|willing|open to|aceita|topa)\b.{0,50}\b(remot[oaes]*|remotely|home office|teletrabalho)\b|\b(work|trabalhar)\b.{0,20}\bremot`)
	// workModelQ asks which work format you take, with the formats as
	// options; remoteOption is the remote one.
	workModelQ   = regexp.MustCompile(`\b(formato|modelo|modalidade|regime|tipo) de (trabalho|atuacao)\b|\bwork (model|arrangement|format|setup|mode)\b|\bworkplace (type|preference)\b`)
	remoteOption = regexp.MustCompile(`^(100% )?(remot[oa]|remote|home office|teletrabalho)\b`)
	onSiteQ      = regexp.MustCompile(`\b(presencial|hibrid[oa]|hybrid|on-?site|in the office|no escritorio|relocat|mudanca|mudar)`)
)

// remote answers "can you work remotely?" with yes: jobpilot applies only
// to remote jobs, and the profile's location says remote.
func (r *Resolver) remote(f Field, q string, l Lang) (Answer, bool) {
	if workModelQ.MatchString(q) && f.Kind.Choice() {
		for _, o := range f.Options {
			if remoteOption.MatchString(Fold(o)) && !onSiteQ.MatchString(Fold(o)) {
				return Answer{Value: o, Source: "remote work (remote jobs only)"}, true
			}
		}
		return Answer{}, false
	}
	if !remoteQ.MatchString(q) || onSiteQ.MatchString(q) || f.Kind == KindTextarea || f.Kind == KindNumber {
		return Answer{}, false
	}
	if f.Kind == KindText && len(f.Options) == 0 && !strings.HasSuffix(strings.TrimRight(q, "* "), "?") {
		return Answer{}, false
	}
	return Answer{Value: pick(l, "Yes", "Sim"), Source: "remote work (remote jobs only)"}, true
}

// numberedQ is the number some forms put in front of each question
// ("2. Você já ...").
var numberedQ = regexp.MustCompile(`^\d{1,2}\s*[.)]\s+`)

// questionText drops the question number and the colon after the question
// mark ("2. você já trabalhou na x?:" -> "você já trabalhou na x?").
func questionText(q string) string {
	q = numberedQ.ReplaceAllString(q, "")
	return strings.TrimSpace(strings.TrimRight(q, ":* "))
}

var (
	// employerQ asks whether the candidate works or worked at a company;
	// group 1 names it ("na quality digital ou na techsupply").
	employerQ = regexp.MustCompile(`^(?:voce )?(?:ja )?(?:trabalha|trabalhou|trabalhava|atua|atuou|e|foi) (?:atualmente )?(?:(?:funcionari[oa]|colaborador[a]?|ex-?(?:funcionari[oa]|colaborador[a]?)) )?(?:na|no|nesta|nessa|para a|para o|pela|pelo|da|do|em) (?:empresa )?(.+?)\??$|^(?:have you (?:ever )?(?:worked|been employed) (?:at|for|with)|do you (?:currently )?work (?:at|for)|are you (?:a |an )?(?:current |former |previous )?employee (?:of|at)|(?:are|were) you (?:ever )?employed (?:at|by)) (.+?)\??$`)
	// ownCompany is the company of the posting named without its name.
	ownCompany = regexp.MustCompile(`^(?:esta|essa|nossa) empresa\b|^(?:this|our) company\b|^us\b|^(?:the )?company\b`)
)

// employer answers "have you worked at <this company>?": yes only when a
// company of the profile's experience is named in the question, no when the
// question names the posting's company (or "this company") and none of the
// profile's.
func (r *Resolver) employer(f Field, q string, l Lang) (Answer, bool) {
	if r.Profile == nil || f.Kind == KindNumber || f.Kind == KindFile {
		return Answer{}, false
	}
	m := employerQ.FindStringSubmatch(q)
	if m == nil {
		return Answer{}, false
	}
	named := strings.TrimSpace(m[1] + m[2])
	company := Fold(r.Job.Company)
	if !ownCompany.MatchString(named) && (company == "" || !strings.Contains(named, company)) {
		return Answer{}, false
	}
	for _, e := range r.Profile.Experience {
		if c := Fold(e.Company); c != "" && containsWord(named, c) {
			return Answer{Value: pick(l, "Yes", "Sim"), Source: "employer in the profile (" + e.Company + ")"}, true
		}
	}
	return Answer{Value: pick(l, "No", "Não"), Source: "employer not in the profile"}, true
}

func (r *Resolver) referral(f Field, q string, l Lang) (Answer, bool) {
	if !referralQ.MatchString(q) || f.Kind == KindTextarea || (f.Kind == KindText && !f.Kind.Choice() && len(f.Options) == 0 && !strings.HasSuffix(q, "?")) {
		return Answer{}, false
	}
	return Answer{Value: pick(l, "No", "Não"), Source: "referral: none"}, true
}

func (r *Resolver) isCoverLetter(f Field, q string) bool {
	return (f.Kind == KindTextarea || f.Kind == KindText) &&
		(coverQ.MatchString(q) || strings.Contains(Fold(f.Hint), "cover_letter"))
}

// coverLetter pastes the tailored cover letter when there is one; without
// it the box goes to the Fallback (the LLM), then to the short note.
func (r *Resolver) coverLetter(f Field, q string, _ Lang) (Answer, bool) {
	if !r.isCoverLetter(f, q) || !exists(r.Files.CoverLetter) {
		return Answer{}, false
	}
	return Answer{Value: r.CoverLetter(), Source: "cover letter"}, true
}

var freeTextQ = regexp.MustCompile(`additional information|anything else|is there anything|algo mais|informacoes adicionais|informacao adicional|comentarios|comments|message to (the )?(hiring|recruit)|mensagem (para|ao)|observacoes|notes?$`)

// freeText puts the hidden instructions in an "anything else" box, and
// leaves it empty otherwise.
func (r *Resolver) freeText(f Field, q string, _ Lang) (Answer, bool) {
	if (f.Kind != KindTextarea && f.Kind != KindText) || !freeTextQ.MatchString(q) {
		return Answer{}, false
	}
	if ins := r.Instructions(); len(ins) > 0 {
		return Answer{Value: instructionLine(ins), Source: "job instructions"}, true
	}
	return Answer{Skip: true, Source: "optional"}, true
}

func instructionLine(ins []Instruction) string {
	var toks []string
	for _, i := range ins {
		toks = append(toks, i.Token)
	}
	return strings.Join(toks, " ")
}

// CoverLetter returns the tailored cover letter (Files.CoverLetter) or a
// short note built only from the profile's contact data, in the language of
// the job, with the hidden instructions appended.
func (r *Resolver) CoverLetter() string {
	var text string
	if exists(r.Files.CoverLetter) {
		if b, err := os.ReadFile(r.Files.CoverLetter); err == nil {
			text = strings.TrimSpace(string(b))
		}
	}
	if text == "" && r.Profile != nil {
		p := r.Profile
		l := DetectLang(r.Job.Description)
		var b strings.Builder
		if l == PT {
			fmt.Fprintf(&b, "Olá, equipe %s.\n\nTenho interesse na vaga de %s. Meu currículo está anexo.", r.Job.Company, r.Job.Title)
		} else {
			fmt.Fprintf(&b, "Hello %s team,\n\nI am applying for the %s role. My resume is attached.", r.Job.Company, r.Job.Title)
		}
		var links []string
		if p.LinkedIn != "" {
			links = append(links, "LinkedIn: "+withScheme(p.LinkedIn))
		}
		if p.GitHub != "" {
			links = append(links, "GitHub: "+withScheme(p.GitHub))
		}
		if len(links) > 0 {
			b.WriteString("\n" + strings.Join(links, "\n"))
		}
		b.WriteString(pick(l, "\n\nBest regards,\n", "\n\nAtenciosamente,\n") + p.Name)
		text = b.String()
	}
	if ins := r.Instructions(); len(ins) > 0 {
		var missing []string
		for _, i := range ins {
			if !strings.Contains(text, i.Token) {
				missing = append(missing, i.Token)
			}
		}
		if len(missing) > 0 {
			text += "\n\n" + strings.Join(missing, " ")
		}
	}
	return text
}

// containsWord reports whether s holds w as whole words ("beta" is in
// "na beta ou" but not in "betamax").
func containsWord(s, w string) bool {
	return regexp.MustCompile(`(^|[^\pL\pN])` + regexp.QuoteMeta(w) + `($|[^\pL\pN])`).MatchString(s)
}
