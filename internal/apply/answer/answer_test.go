package answer

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/victorcamposr/jobpilot/internal/profile"
)

var testNow = time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)

func testProfile(t *testing.T) (*profile.Profile, *profile.Answers) {
	t.Helper()
	p := &profile.Profile{
		Name:     "Ana Maria Example",
		Location: "Campinas, SP (remote)",
		Email:    "ana@example.com",
		Phone:    "+55 19 90000-0000",
		LinkedIn: "linkedin.com/in/ana-example",
		GitHub:   "github.com/ana-example",
		Languages: []profile.Language{{Name: "Português", Level: "nativo", NameEN: "Portuguese", LevelEN: "native"},
			{Name: "Inglês", Level: "intermediário", NameEN: "English", LevelEN: "intermediate"}},
		Skills: []profile.Skill{
			{Name: "Go", Aliases: []string{"Golang"}, Evidence: profile.EvidenceWork},
			{Name: "Node.js", Aliases: []string{"Node"}, Evidence: profile.EvidenceWork},
			{Name: "Docker", Evidence: profile.EvidenceWork},
			{Name: "Kubernetes", Aliases: []string{"k8s"}, Evidence: profile.EvidenceProject},
			{Name: "Apache Kafka", Aliases: []string{"Kafka"}, Evidence: profile.EvidenceStudying},
			{Name: "PostgreSQL", Aliases: []string{"Postgres"}, Evidence: profile.EvidenceWork},
		},
		Experience: []profile.Experience{
			{ID: "now", Company: "Acme", Title: "Backend Developer", Start: "2025-03", Facts: []profile.Fact{
				{ID: "a1", Text: "Builds Go services", Skills: []string{"Go", "PostgreSQL"}},
			}},
			{ID: "before", Company: "Beta", Title: "Developer", Start: "2022-06", End: "2025-03", Facts: []profile.Fact{
				{ID: "b1", Text: "Node.js APIs", Skills: []string{"Node", "Docker"}},
				{ID: "b2", Text: "Some Go tools", Skills: []string{"Golang"}},
			}},
			{ID: "old", Company: "Gamma", Title: "Support Analyst", Start: "2020-01", End: "2021-12", Facts: []profile.Fact{
				{ID: "c1", Text: "Docker images", Skills: []string{"Docker"}},
			}},
		},
		Projects: []profile.Project{
			{ID: "p", Name: "Side", Start: "2026-01", Stack: []string{"Go", "Kubernetes"}, Facts: []profile.Fact{
				{ID: "p1", Text: "Runs on k8s", Skills: []string{"k8s"}},
			}},
		},
	}
	if err := p.Validate(); err != nil {
		t.Fatal(err)
	}
	a := &profile.Answers{
		Contracts: []string{"clt", "pj"},
		Salary: profile.Salary{Currency: "BRL",
			CLT: profile.SalaryRange{Floor: 6000, DefaultMin: 7000, DefaultMax: 8000},
			PJ:  profile.SalaryRange{Floor: 9000, DefaultMin: 10000, DefaultMax: 11000}},
		NoticePeriodDays:        0,
		YearsGo:                 4,
		YearsBackend:            4,
		WorkAuthorizationBrazil: true,
		EnglishLevel:            "intermediário",
		CPF:                     "52998224725",
		Custom: []profile.CustomAnswer{
			{Match: "(?i)how did you hear|como (você )?(ficou sabendo|conheceu)", Answer: "LinkedIn"},
			{Match: "(?i)relocat", Answer: "No, remote only."},
		},
	}
	if err := a.Validate(); err != nil {
		t.Fatal(err)
	}
	return p, a
}

func newResolver(t *testing.T, job Job) *Resolver {
	p, a := testProfile(t)
	dir := t.TempDir()
	pdf := filepath.Join(dir, "resume.pdf")
	docx := filepath.Join(dir, "resume.docx")
	os.WriteFile(pdf, []byte("%PDF"), 0o600)
	os.WriteFile(docx, []byte("PK"), 0o600)
	return &Resolver{Profile: p, Answers: a, Job: job, Files: Files{ResumePDF: pdf, ResumeDOCX: docx},
		Fallback: Unknown{}, Now: func() time.Time { return testNow }}
}

func TestResolve(t *testing.T) {
	job := Job{Company: "Acme", Title: "Go Engineer", Description: "We build payments. You will work with Go."}
	r := newResolver(t, job)
	yn := []string{"Yes", "No"}
	sn := []string{"Sim", "Não"}
	cases := []struct {
		label   string
		kind    Kind
		options []string
		hint    string
		want    string // "" means unanswered; "-" means skipped on purpose
	}{
		// identity and contact
		{"First Name*", KindText, nil, "first_name", "Ana"},
		{"Nome*", KindText, nil, "first_name", "Ana"},
		{"Sobrenome*", KindText, nil, "last_name", "Maria Example"},
		{"Last Name", KindText, nil, "", "Maria Example"},
		{"Full name✱", KindText, nil, "name", "Ana Maria Example"},
		{"Name", KindText, nil, "_systemfield_name", "Ana Maria Example"},
		{"Nome completo", KindText, nil, "", "Ana Maria Example"},
		{"First and Last Name", KindText, nil, "_systemfield_name", "Ana Maria Example"},
		{"Telephone Number", KindTel, nil, "", "+55 19 90000-0000"},
		{"E-mail*", KindText, nil, "email", "ana@example.com"},
		{"Email", KindEmail, nil, "", "ana@example.com"},
		{"Se sim, informe o e-mail corporativo da pessoa que te indicou!", KindText, nil, "", ""},
		{"Phone", KindTel, nil, "", "+55 19 90000-0000"},
		{"Telefone celular (WhatsApp)", KindText, nil, "", "+55 19 90000-0000"},
		{"LinkedIn URL", KindText, nil, "urls[LinkedIn]", "https://linkedin.com/in/ana-example"},
		{"Qual é o seu perfil do Linkedin? *", KindText, nil, "", "https://linkedin.com/in/ana-example"},
		{"GitHub URL", KindText, nil, "", "https://github.com/ana-example"},
		{"Portfolio URL", KindText, nil, "", "https://github.com/ana-example"},
		{"Twitter URL", KindText, nil, "", "-"},
		{"Current company", KindText, nil, "org", "Acme"},
		{"Current Title", KindText, nil, "", "Backend Developer"},
		{"Cargo atual", KindText, nil, "", "Backend Developer"},
		{"Current location", KindText, nil, "location", "Campinas, SP, Brazil"},
		{"Localização (Cidade)*", KindCombobox, nil, "candidate-location", "Campinas"},
		{"País*", KindCombobox, []string{"Argentina", "Brasil", "Chile"}, "country", "Brasil"},
		{"Country", KindSelect, []string{"Brazil", "Canada"}, "", "Brazil"},
		{"Preferred name", KindText, nil, "", "-"},
		// custom answers
		{"How did you hear about this job?", KindText, nil, "", "LinkedIn"},
		{"Como você conheceu a nossa empresa?", KindSelect, []string{"Indicação", "LinkedIn", "Outro"}, "", "LinkedIn"},
		{"Como você conheceu a nossa empresa? *", KindCheckbox, []string{"Amigos", "Redes sociais", "Outro"}, "", "Redes sociais"},
		{"How did you hear about us?", KindSelect, []string{"Friend", "Glassdoor", "Other"}, "", ""},
		{"Você é indicação de alguma pessoa que trabalha com a gente?*", KindCombobox, []string{"Yes", "No"}, "", "No"},
		{"Were you referred by an employee?", KindRadio, yn, "", "No"},
		{"Você foi indicado por alguém da empresa?", KindRadio, []string{"Não", "Sim"}, "isIndication", "Não"},
		{"Você tem disponibilidade para trabalhar no modelo remoto?*", KindRadio, []string{"Sim", "Não"}, "workModel", "Sim"},
		{"Are you available to work remotely?", KindRadio, yn, "", "Yes"},
		{"Você tem disponibilidade para trabalhar no modelo híbrido?", KindRadio, []string{"Sim", "Não"}, "", ""},
		{"Pretensão salarial como PJ*", KindText, nil, "salaryExpectation R$ 0.000,00", "10500"},
		{"Se sim, informe o e-mail corporativo da pessoa que te indicou!", KindText, nil, "", "-"},
		{"If yes, please describe", KindTextarea, nil, "", "-"},
		{"Are you willing to relocate?", KindText, nil, "", "No, remote only."},
		// salary
		{"Qual é a sua pretensão salarial?*", KindText, nil, "", "R$ 7.000 a R$ 8.000 (CLT)"},
		{"What are your salary expectations?", KindText, nil, "", "R$ 7,000 to R$ 8,000 per month (CLT)"},
		{"Expected monthly salary (BRL)", KindNumber, nil, "", "7500"},
		{"Pretensão salarial (apenas números)", KindText, nil, "", "7500"},
		{"Pretensão salarial PJ", KindText, nil, "", "R$ 10.000 a R$ 11.000 (PJ)"},
		{"Qual é a sua pretensão salarial?", KindSelect, []string{"Até R$ 5.000", "De R$ 5.001 a R$ 8.000", "De R$ 8.001 a R$ 12.000", "Acima de R$ 12.000"}, "", "De R$ 5.001 a R$ 8.000"},
		{"Current salary", KindText, nil, "", ""},
		{"Qual o seu último/atual salário? *", KindRadio, []string{"8.001 - 9.000", "9.001 - 10.000"}, "", ""},
		{"Qual é a sua disponibilidade referente ao formato de trabalho? *", KindRadio, []string{"Híbrido (2 dias presenciais por semana)", "Remoto", "Presencial"}, "", "Remoto"},
		{"Modelo de trabalho", KindSelect, []string{"Presencial", "Híbrido"}, "", ""},
		// years of experience
		{"How many years of experience do you have with Go?", KindNumber, nil, "", "4"},
		{"Years of professional experience with Golang", KindText, nil, "", "4"},
		{"Quantos anos de experiência você tem com Golang?", KindText, nil, "", "4"},
		{"Tempo de experiência com Node.js", KindText, nil, "", "3"},
		{"How many years of experience do you have with Docker?", KindSelect, []string{"0-1", "1-3", "3-5", "5+"}, "", "3-5"},
		{"Years of experience with Kubernetes", KindNumber, nil, "", "0"},
		{"Years of experience with Kafka", KindNumber, nil, "", "0"},
		{"Years of experience with Rust", KindNumber, nil, "", "0"},
		{"How many years of experience with Go do you have?", KindSelect, []string{"Less than 1 year", "1-2 years", "3-4 years", "5+ years"}, "", "3-4 years"},
		{"Há quanto tempo você trabalha com PostgreSQL?", KindText, nil, "", "2"},
		{"How many years of professional experience do you have?", KindNumber, nil, "", "4"},
		{"Anos de experiência com desenvolvimento backend", KindText, nil, "", "4"},
		{"Years of experience in a startup environment", KindNumber, nil, "", ""},
		{"Golang experience (years)", KindNumber, nil, "", "4"},
		// yes/no experience
		{"Do you have experience with Go?", KindRadio, yn, "", "Yes"},
		{"Do you have professional experience with Kubernetes?", KindRadio, yn, "", "Yes"},
		{"Do you have experience with Kafka?", KindRadio, yn, "", "No"},
		{"Have you worked with Rust?", KindSelect, yn, "", "No"},
		{"Você possui experiência com Docker?", KindRadio, sn, "", "Sim"},
		{"Você já trabalhou com Kafka?", KindRadio, sn, "", "Não"},
		{"Possui conhecimento em Go e Rust?", KindRadio, sn, "", "Não"},
		{"Do you have experience with Go or Rust?", KindButtons, yn, "", "Yes"},
		{"Do you have experience working in a fast-paced startup?", KindRadio, yn, "", ""},
		// experience with or as something the profile never mentions: no / 0
		{"Do you have previous experience as an accountant or financial analyst?", KindRadio, yn, "", "No"},
		{"Have you worked as a data scientist?", KindSelect, yn, "", "No"},
		{"How many years of experience do you have as an accountant?", KindNumber, nil, "", "0"},
		{"Do you have experience with accounting?", KindRadio, yn, "", "No"},
		{"Years of experience with SAP", KindNumber, nil, "", "0"},
		{"Do you have experience with double-entry bookkeeping and financial reconciliation tools?", KindRadio, yn, "", "No"},
		{"Possui experiência em desenvolvimento com Golang?", KindRadio, sn, "", "Sim"},
		{"Possui experiência em desenvolvimento com Rust?", KindRadio, sn, "", "Não"},
		{"Você possui experiência como contador?", KindRadio, sn, "", "Não"},
		{"Você já trabalhou como analista financeiro?", KindRadio, sn, "", "Não"},
		{"Quantos anos de experiência como contador?", KindText, nil, "", "0"},
		{"Possui experiência com contabilidade?", KindRadio, sn, "", "Não"},
		// ... but a role or thing the profile may back is left for the fallback
		{"Do you have experience as a backend developer?", KindRadio, yn, "", ""},
		{"Do you have experience as a software engineer?", KindRadio, yn, "", ""},
		{"Você possui experiência como desenvolvedor backend?", KindRadio, sn, "", ""},
		{"Do you have experience with API design?", KindRadio, yn, "", ""},
		{"Years of experience as a support analyst", KindNumber, nil, "", ""},
		{"Do you have experience as part of a distributed team?", KindRadio, yn, "", ""},
		{"Age in years", KindNumber, nil, "", ""},
		// contractor (PJ): from the contracts in answers.yaml
		{"Can you work as a sole proprietor and issue invoices?", KindButtons, yn, "", "Yes"},
		{"Você aceita contratação PJ (emitir nota fiscal)?", KindRadio, sn, "", "Sim"},
		{"Você possui CNPJ ativo?", KindRadio, sn, "", ""},
		{"Have you worked as a developer or an accountant?", KindRadio, yn, "", ""},
		{"Have you worked as a developer and an accountant?", KindRadio, yn, "", "No"},
		// notice period, authorization, location
		{"What is your notice period?", KindText, nil, "", "Immediately"},
		{"Qual é a sua disponibilidade para início?", KindText, nil, "", "Imediata"},
		{"Earliest start date", KindDate, nil, "", "2026-12-06"},
		{"When can you start?", KindSelect, []string{"Immediately", "2 weeks", "1 month"}, "", "Immediately"},
		{"Are you legally authorized to work in Brazil?", KindRadio, yn, "", "Yes"},
		{"Are you legally authorized to work in the United States?", KindRadio, yn, "", "No"},
		{"Will you now or in the future require sponsorship for employment visa status?", KindRadio, yn, "", "No"},
		{"Will you require visa sponsorship to work in the US?", KindRadio, yn, "", "Yes"},
		{"Você possui autorização para trabalhar no Brasil?", KindRadio, sn, "", "Sim"},
		{"Are you currently located in Brazil?", KindButtons, yn, "", "Yes"},
		{"Are you located in Canada?", KindButtons, yn, "", "No"},
		// English
		{"What is your conversational English Level?", KindRadio, []string{"A1 - Elementary", "A2 - Pre Intermediate", "B1 - Intermediate", "B2 - Upper Intermediate", "C1 - Advanced", "C2 - Proficiency"}, "", "B1 - Intermediate"},
		{"Nível de inglês", KindSelect, []string{"Básico", "Intermediário", "Avançado", "Fluente"}, "", "Intermediário"},
		{"English level", KindText, nil, "", "Intermediate (B1)"},
		{"Do you speak English fluently?", KindRadio, yn, "", "No"},
		{"Are you comfortable communicating in English?", KindRadio, yn, "", "Yes"},
		// demographic and consent
		{"Gender", KindSelect, []string{"Male", "Female", "Decline To Self Identify"}, "", "Decline To Self Identify"},
		{"Are you Hispanic/Latino?", KindSelect, []string{"Yes", "No", "Decline To Self Identify"}, "", "Decline To Self Identify"},
		{"Veteran Status", KindSelect, []string{"I am a veteran", "I am not a protected veteran", "I don't wish to answer"}, "", "I don't wish to answer"},
		{"Raça/cor", KindSelect, []string{"Branca", "Parda", "Prefiro não informar"}, "", "Prefiro não informar"},
		{"Gênero", KindText, nil, "", "-"},
		{"", KindCheckbox, []string{"I agree"}, "_systemfield_data_consent_ack", "I agree"},
		{"I have read and agree to the Privacy Policy", KindCheckbox, nil, "", "checked"},
		{"Send me future job opportunities", KindCheckbox, nil, "", "-"},
		{"Do you agree to allow Acme to contact you about job opportunities for up to 2 years? Recruiting Privacy Policy", KindCheckbox, []string{"I agree"}, "I agree", "-"},
		{"What level of Portuguese do you have?", KindRadio, []string{"Beginner", "Intermediate", "Advanced", "Fluent"}, "", "Fluent"},
		{"What level of English do you have?", KindRadio, []string{"Beginner", "Intermediate", "Advanced", "Fluent"}, "", "Intermediate"},
		{"Nível de português", KindSelect, []string{"Básico", "Intermediário", "Avançado", "Nativo"}, "", "Nativo"},
		{"Você fala português?", KindRadio, sn, "", "Sim"},
		{"CloudWalk is not responsible for visa issuance or legalization in the candidate's country. Please, confirm that you read it.", KindCheckbox, nil, "", "checked"},
		{"Are you subject to any employment agreements and/or post-employment restrictions with your current employer or a past employer?*", KindSelect, yn, "", ""},
		{"Interview Recording Consent", KindRadio, []string{"Yes, I consent to be recorded", "Opt out of recording"}, "", "Yes, I consent to be recorded"},
		{"The interview may be recorded in various formats, including audio, video, and/or transcript, and reviewed by the hiring team for internal evaluation purposes only.", KindRadio, []string{"I understand and provide consent.", "I do not consent to a recorded interview."}, "", "I understand and provide consent."},
		{"Consentimento D&I: autorizo o tratamento dos meus dados para fins de diversidade*", KindRadio, []string{"Sim, autorizo", "Não autorizo"}, "", "Sim, autorizo"},
		{"Li e concordo com os Termos de Uso e a Política de Privacidade (LGPD)", KindCheckbox, nil, "", "checked"},
		{"Quero receber novidades e vagas por e-mail", KindCheckbox, nil, "", "-"},
		{"Can we contact you about future job opportunities?*", KindRadio, yn, "", "No"},
		{"Você se identifica como pessoa LGBTQIA+?", KindRadio, []string{"Sim", "Não", "Prefiro não informar"}, "", "Prefiro não informar"},
		{"Qual é a sua raça/etnia (autodeclaração)?", KindText, nil, "", "-"},
		{"Do you identify as transgender?", KindSelect, []string{"Yes", "No"}, "", ""},
		// files and cover letter
		{"Resume/CV", KindFile, nil, "resume", "file resume.pdf"},
		{"Anexar", KindFile, nil, "resume", "file resume.pdf"},
		{"Cover Letter", KindFile, nil, "cover_letter", "-"},
		// questions from a real English Greenhouse form (testdata/greenhouse-en.html)
		{"Please select your Country Phone Code*", KindCombobox, []string{"Argentina (+54)", "Brazil (+55)", "Chile (+56)"}, "", "Brazil (+55)"},
		{"How many years of experience do you have working with Node.js or Golang?*", KindText, nil, "", "4"},
		{"If you’re currently employed, where are you currently working? (please enter the full company name)*", KindText, nil, "", "Acme"},
		{"What is your current base salary? (in reais) *", KindText, nil, "", ""},
		{"Do you currently receive any variable compensation (e.g., Annual Bonus/PLR, Commissions, Stock Options)?", KindText, nil, "", ""},
		{"What is your expected base salary for this role? (in reais)*", KindText, nil, "", "R$ 7,000 to R$ 8,000 per month (CLT)"},
		{"If you selected \"Other\", please specify.", KindText, nil, "", "-"},
		{"Do you self-identify as belonging to an underrepresented group?", KindCombobox, []string{"Yes", "No", "I prefer not to answer"}, "", "I prefer not to answer"},
		{"Which gender do you self-identify with?", KindCombobox, nil, "", "-"},
		{"Personal pronoun (optional):", KindCheckbox, []string{"She / Her / Hers", "He / Him / His"}, "", "-"},
		// unknown
		{"What excites you about the opportunity to join Acme?", KindTextarea, nil, "", ""},
		{"Qual é o seu CPF? (Formato: XXX.XXX.XXX-XX)*", KindText, nil, "", "529.982.247-25"},
		{"CPF (somente números)", KindText, nil, "", "52998224725"},
		{"Additional information", KindTextarea, nil, "", "-"},
	}
	for _, c := range cases {
		f := Field{Label: c.label, Kind: c.kind, Options: c.options, Hint: c.hint, Required: true}
		if c.want == "-" {
			f.Required = false
		}
		a, ok, err := r.Resolve(context.Background(), f)
		if err != nil {
			t.Fatalf("%q: %v", c.label, err)
		}
		got := ""
		if ok {
			got = a.Display()
			if a.Skip {
				got = "-"
			}
			if a.File != "" {
				got = "file " + filepath.Base(a.File)
			}
		}
		if got != c.want {
			t.Errorf("%-75q got %q (%s), want %q", c.label, got, a.Source, c.want)
		}
	}
}

func TestAuthorizationRoleCountry(t *testing.T) {
	yn := []string{"Yes", "No"}
	auth := "Are you legally authorized to work in the country that this role is based?"
	visa := "Do you need, or will you need in the future, any immigration-related support or sponsorship to work in the country where this role is based?"
	cases := []struct {
		loc, q, want string
	}{
		{"México", auth, "No"},
		{"México", visa, "Yes"},
		{"São Paulo, Brasil", auth, "Yes"},
		{"Brazil", visa, "No"},
		{"América Latina", auth, "Yes"},
		{"", auth, ""},
		{"Remote", visa, ""},
		{"", "Are you legally authorized to work in Brazil?", "Yes"},
	}
	for _, c := range cases {
		r := newResolver(t, Job{Company: "Acme", Title: "Go Developer", Location: c.loc})
		a, ok, err := r.Resolve(context.Background(), Field{Label: c.q, Kind: KindRadio, Options: yn, Required: true})
		if err != nil {
			t.Fatal(err)
		}
		got := ""
		if ok {
			got = a.Value
		}
		if got != c.want {
			t.Errorf("%q in %q: got %q (%s), want %q", c.q[:40], c.loc, got, a.Source, c.want)
		}
	}
}

func TestSalaryFromJob(t *testing.T) {
	cases := []struct {
		job  Job
		want string
	}{
		{Job{Salary: "R$ 12.000 - R$ 16.000"}, "R$ 14.000 por mês (CLT)"},
		{Job{Salary: "R$ 4.000 a R$ 6.000", Contract: "clt"}, "R$ 6.000 por mês (CLT)"},                       // floor wins
		{Job{Salary: "BRL 180,000 - 240,000 per year"}, "R$ 17.500 por mês (CLT)"},                            // yearly -> monthly
		{Job{Salary: "$120K – $150K • Offers Equity"}, "R$ 7.000 a R$ 8.000 (CLT)"},                           // other currency: defaults
		{Job{Description: "Contratação PJ. Faixa: R$ 15.000 a R$ 18.000 por mês."}, "R$ 16.500 por mês (PJ)"}, // range in the text
		{Job{Description: "Modelo de contratação: PJ"}, "R$ 10.000 a R$ 11.000 (PJ)"},                         // contract hinted
		{Job{Salary: "USD 4000-5000 / hour"}, "R$ 7.000 a R$ 8.000 (CLT)"},                                    // hourly ignored
		{Job{Salary: "R$ 7.000,00 a R$ 8.000,00", Contract: "pj"}, "R$ 9.000 por mês (PJ)"},                   // PJ floor
		{Job{Salary: "R$ 9k - 11k"}, "R$ 10.000 por mês (CLT)"},                                               // k suffix
		{Job{Salary: "R$ 20.000"}, "R$ 20.000 por mês (CLT)"},                                                 // single value
		{Job{Salary: "", Description: "Salary: competitive"}, "R$ 7.000 a R$ 8.000 (CLT)"},                    // nothing
		{Job{Salary: "R$ 12.000 - R$ 16.000", Description: "Contract: PJ"}, "R$ 14.000 por mês (PJ)"},         // above PJ floor
		{Job{Salary: "R$ 12.000 - R$ 16.000", Contract: "clt", Description: "x"}, "R$ 14.000 por mês (CLT)"},  // job contract
		{Job{Salary: "R$ 3.000 - R$ 4.000", Contract: "pj"}, "R$ 9.000 por mês (PJ)"},                         // way below
		{Job{Salary: "R$ 10.000 - R$ 10.000"}, "R$ 10.000 por mês (CLT)"},                                     // flat range
		{Job{Salary: "R$ 15.000 - R$ 12.000"}, "R$ 13.500 por mês (CLT)"},                                     // reversed
		{Job{Salary: "R$ 12.345 - R$ 16.000"}, "R$ 14.200 por mês (CLT)"},                                     // rounded to 100
		{Job{Salary: "EUR 60000 per year"}, "R$ 7.000 a R$ 8.000 (CLT)"},                                      // euro
	}
	for _, c := range cases {
		c.job.Company, c.job.Title = "Acme", "Dev"
		r := newResolver(t, c.job)
		a, ok, _ := r.Resolve(context.Background(), Field{Label: "Pretensão salarial", Kind: KindText, Required: true})
		if !ok || a.Value != c.want {
			t.Errorf("salary %q / %q: got %q (%v), want %q", c.job.Salary, c.job.Description, a.Value, ok, c.want)
		}
	}
	// A number field always gets one value: the job midpoint or the default midpoint.
	r := newResolver(t, Job{Salary: "R$ 12.000 - R$ 16.000"})
	if a, _, _ := r.Resolve(context.Background(), Field{Label: "Salary expectation", Kind: KindNumber}); a.Value != "14000" {
		t.Errorf("number with job range = %q", a.Value)
	}
}

func TestSalaryPerHour(t *testing.T) {
	cases := []struct {
		job  Job
		q    string
		kind Kind
		want string
	}{
		{Job{}, "Qual é a sua pretensão salarial em valor/hora?", KindText, "63"},
		{Job{}, "Pretensão salarial por hora", KindText, "R$ 63 por hora (PJ)"},
		{Job{}, "Expected hourly compensation", KindNumber, "63"},
		{Job{Salary: "R$ 12.000 - R$ 16.000"}, "Pretensão por hora", KindNumber, "83"},
		{Job{Contract: "clt"}, "Pretensão por hora", KindNumber, "45"},
		{Job{}, "Pretensão salarial para 8 horas por dia", KindNumber, "7500"},
		{Job{}, "Pretensão salarial (carga horária de 40h semanais)", KindNumber, "7500"},
	}
	for _, c := range cases {
		c.job.Company, c.job.Title = "Acme", "Dev"
		r := newResolver(t, c.job)
		a, ok, _ := r.Resolve(context.Background(), Field{Label: c.q, Kind: c.kind, Required: true})
		if !ok || a.Value != c.want {
			t.Errorf("%q: got %q (%v), want %q", c.q, a.Value, ok, c.want)
		}
	}
}

func TestProfessionalYears(t *testing.T) {
	p, _ := testProfile(t)
	cases := map[string]int{
		"Go":         5, // 2022-06..2026-12 = 55 months, the overlap month counted once
		"golang":     5,
		"Node.js":    3, // 2022-06..2025-03 = 34 months
		"Docker":     5, // 24 + 34 months
		"PostgreSQL": 2, // 2025-03..2026-12 = 22 months, rounded to the nearest year
		"Kubernetes": 0, // project only
		"Kafka":      0, // studying
		"Rust":       0, // absent
	}
	for skill, want := range cases {
		if got := ProfessionalYears(p, skill, testNow); got != want {
			t.Errorf("%s: %d years, want %d", skill, got, want)
		}
	}
}

func TestYearsRounding(t *testing.T) {
	p, _ := testProfile(t)
	p.Experience = []profile.Experience{{ID: "x", Company: "X", Title: "Dev", Start: "2026-06", Facts: []profile.Fact{
		{ID: "x1", Text: "PostgreSQL schemas", Skills: []string{"PostgreSQL"}},
	}}}
	for months, want := range map[int]int{5: 0, 6: 1, 7: 1, 17: 1, 18: 2} {
		now := time.Date(2026, time.Month(6+months-1), 15, 0, 0, 0, 0, time.UTC)
		if got := ProfessionalYears(p, "PostgreSQL", now); got != want {
			t.Errorf("%d months: %d years, want %d", months, got, want)
		}
	}
}

// years_go and years_backend are the owner's override and the ceiling for
// Go and back-end questions, whatever the profile dates add up to.
func TestYearsOverride(t *testing.T) {
	r := newResolver(t, Job{Company: "Acme", Title: "Dev"})
	r.Answers.YearsGo, r.Answers.YearsBackend = 1, 1
	for q, want := range map[string]string{
		"How many years of experience do you have with Go?":      "1",
		"Quantos anos de experiência você tem com Golang?":       "1",
		"How many years of professional experience do you have?": "1",
		"Years of experience in back-end development":            "1",
		"How many years of experience do you have with Docker?":  "5",
		"Years of experience with Kubernetes":                    "0",
	} {
		a, ok, _ := r.Resolve(context.Background(), Field{Label: q, Kind: KindNumber, Required: true})
		if !ok || a.Value != want {
			t.Errorf("%q: got %q (%v), want %q", q, a.Value, ok, want)
		}
	}
}

func TestFindInstructions(t *testing.T) {
	cases := []struct {
		desc string
		want []string
	}{
		{`Great team. To show you read this, please mention the word "pineapple" in your application.`, []string{"pineapple"}},
		{`If you read this far, include the keyword 'gopher42' in your cover letter.`, []string{"gopher42"}},
		{`Please start your application with "I love Go".`, []string{"I love Go"}},
		{`Add the tag #rocket to your message.`, []string{"#rocket"}},
		{`Use the code word BLUEBIRD when you apply.`, []string{"BLUEBIRD"}},
		{`Para mostrar que leu até aqui, mencione a palavra "abacaxi" na sua candidatura.`, []string{"abacaxi"}},
		{`Escreva o código "GO-2026" no campo de observações.`, []string{"GO-2026"}},
		{`Inclua a palavra-chave Tartaruga na sua mensagem.`, []string{"Tartaruga"}},
		{`Comece sua mensagem com "Olá, mundo".`, []string{"Olá, mundo"}},
		{`We use Go and Postgres. Mention your favorite project in the interview.`, nil},
		{`Use the word below in your application.`, nil},
	}
	for _, c := range cases {
		var got []string
		for _, i := range FindInstructions(c.desc) {
			got = append(got, i.Token)
		}
		if strings.Join(got, "|") != strings.Join(c.want, "|") {
			t.Errorf("%q: got %q, want %q", c.desc, got, c.want)
		}
	}
}

func TestCoverLetter(t *testing.T) {
	r := newResolver(t, Job{Company: "Acme", Title: "Go Engineer",
		Description: "You will build APIs. Mention the word \"pineapple\" in your application."})
	cl := r.CoverLetter()
	for _, want := range []string{"Hello Acme team", "Go Engineer", "https://github.com/ana-example", "pineapple", "Ana Maria Example"} {
		if !strings.Contains(cl, want) {
			t.Errorf("cover letter lacks %q:\n%s", want, cl)
		}
	}
	a, ok, _ := r.Resolve(context.Background(), Field{Label: "Additional information", Kind: KindTextarea})
	if !ok || a.Value != "pineapple" {
		t.Errorf("additional info = %q %v", a.Value, ok)
	}
	pt := newResolver(t, Job{Company: "Acme", Title: "Dev Go", Description: "Você vai trabalhar com Go em uma equipe de pagamentos na empresa."})
	if cl := pt.CoverLetter(); !strings.HasPrefix(cl, "Olá, equipe Acme") {
		t.Errorf("Portuguese cover letter:\n%s", cl)
	}
	// A tailored letter from the out dir wins, and still gets the token.
	f := filepath.Join(t.TempDir(), "cover_letter.txt")
	os.WriteFile(f, []byte("Tailored letter."), 0o600)
	r.Files.CoverLetter = f
	if cl := r.CoverLetter(); cl != "Tailored letter.\n\npineapple" {
		t.Errorf("tailored = %q", cl)
	}
}

func TestPickHelpers(t *testing.T) {
	if i := PickNumber(2, []string{"1", "2", "3", "4", "5+"}); i != 1 {
		t.Errorf("PickNumber single = %d", i)
	}
	if i := PickNumber(7, []string{"1", "2", "3", "4", "5+"}); i != 4 {
		t.Errorf("PickNumber 5+ = %d", i)
	}
	if i := PickNumber(0, []string{"None", "1-2 years"}); i != 0 {
		t.Errorf("PickNumber none = %d", i)
	}
	if i := PickOption("No", []string{"Not sure", "No", "Yes"}); i != 1 {
		t.Errorf("PickOption no = %d", i)
	}
	if DetectLang("Qual é a sua pretensão salarial?") != PT || DetectLang("What are your salary expectations?") != EN {
		t.Error("DetectLang")
	}
}

// TestSalaryOtherCurrency: the ranges are in BRL; a question asking for
// dollars is left for the user instead of answered in reais.
func TestSalaryJunior(t *testing.T) {
	junior := profile.JuniorSalary{CLT: profile.SalaryRange{Floor: 4000, DefaultMin: 4500, DefaultMax: 5000}}
	cases := []struct {
		name   string
		job    Job
		junior profile.JuniorSalary
		want   string
	}{
		{"junior range", Job{Junior: true}, junior, "R$ 4.500 a R$ 5.000 (CLT)"},
		{"other levels keep theirs", Job{}, junior, "R$ 7.000 a R$ 8.000 (CLT)"},
		{"no junior range", Job{Junior: true}, profile.JuniorSalary{}, "R$ 7.000 a R$ 8.000 (CLT)"},
		{"contract left out", Job{Junior: true, Contract: "pj"}, junior, "R$ 10.000 a R$ 11.000 (PJ)"},
		{"job range, junior floor", Job{Junior: true, Salary: "R$ 2.000 a R$ 3.000"}, junior, "R$ 4.000 por mês (CLT)"},
	}
	for _, c := range cases {
		c.job.Company, c.job.Title = "Acme", "Dev"
		r := newResolver(t, c.job)
		r.Answers.Salary.Junior = c.junior
		a, ok, _ := r.Resolve(context.Background(), Field{Label: "Pretensão salarial", Kind: KindText, Required: true})
		if !ok || a.Value != c.want {
			t.Errorf("%s: got %q (%v), want %q", c.name, a.Value, ok, c.want)
		}
	}
}

func TestSalaryOtherCurrency(t *testing.T) {
	r := newResolver(t, Job{Company: "Acme", Title: "Dev"})
	for _, q := range []string{
		"What is your monthly GROSS salary expectation (in US Dollars)?",
		"Salary expectation (USD)",
		"Pretensão salarial em dólares",
		"Expected salary in EUR per month",
	} {
		if a, ok, _ := r.Resolve(context.Background(), Field{Label: q, Kind: KindText, Required: true}); ok {
			t.Errorf("%q answered %q (%s)", q, a.Value, a.Source)
		}
	}
	if a, ok, _ := r.Resolve(context.Background(), Field{Label: "Pretensão salarial (R$)", Kind: KindText}); !ok || !strings.HasPrefix(a.Value, "R$") {
		t.Errorf("BRL question: %q %v", a.Value, ok)
	}
}

func TestPickOptionDecomposed(t *testing.T) {
	// "Não" written as "Na" + U+0303 (inhire.app).
	opts := []string{"Na\u0303o", "Sim"}
	if i := PickOption("Não", opts); i != 0 {
		t.Errorf("decomposed Não: %d", i)
	}
}

// A broad custom pattern that matches first but does not fit the options
// gives way to the next matching entry.
func TestCustomFirstFit(t *testing.T) {
	r := newResolver(t, Job{Company: "Acme"})
	r.Answers.Custom = append([]profile.CustomAnswer{
		{Match: "(?i)current (employer|company)", Answer: "Example Corp"},
		{Match: "(?i)employment agreements?", Answer: "No"},
	}, r.Answers.Custom...)
	if err := r.Answers.Validate(); err != nil {
		t.Fatal(err)
	}
	q := "Are you subject to any employment agreements and/or post-employment restrictions with your current employer or a past employer?*"
	a, ok, err := r.Resolve(context.Background(), Field{Label: q, Kind: KindSelect, Options: []string{"Yes", "No"}, Required: true})
	if err != nil || !ok || a.Value != "No" {
		t.Fatalf("got %q %v %v", a.Value, ok, err)
	}
	a, ok, _ = r.Resolve(context.Background(), Field{Label: "Current employer", Kind: KindText})
	if !ok || a.Value != "Example Corp" {
		t.Fatalf("text field: got %q %v", a.Value, ok)
	}
}

// "I do not consent" is a no, never the yes of a custom "Yes".
func TestPickOptionDoNot(t *testing.T) {
	opts := []string{"I understand and provide consent.", "I do not consent to a recorded interview."}
	if i := PickOption("Yes", opts); i != -1 {
		t.Errorf("Yes picked %q", opts[i])
	}
	if i := PickOption("No", opts); i != 1 {
		t.Errorf("No picked %d", i)
	}
	r := newResolver(t, Job{Company: "Acme"})
	r.Answers.Custom = append([]profile.CustomAnswer{{Match: "(?i)interview may be recorded", Answer: "Yes"}}, r.Answers.Custom...)
	if err := r.Answers.Validate(); err != nil {
		t.Fatal(err)
	}
	q := "The interview may be recorded in various formats, including audio, video, and/or transcript, and reviewed by the hiring team for internal evaluation purposes only."
	a, ok, _ := r.Resolve(context.Background(), Field{Label: q, Kind: KindRadio, Options: opts, Required: true})
	if !ok || a.Value != opts[0] {
		t.Fatalf("got %q %v", a.Value, ok)
	}
}

// A short text box takes one amount for the salary, and the first custom
// answer that fits for the rest; nothing is cut.
func TestMaxLen(t *testing.T) {
	r := newResolver(t, Job{Company: "Acme"})
	a, ok, _ := r.Resolve(context.Background(), Field{Label: "Qual sua pretensão salarial para CLT?", Kind: KindText, Required: true, MaxLen: 20})
	if !ok || utf8.RuneCountInString(a.Value) > 20 || strings.ContainsAny(a.Value, "R$") {
		t.Fatalf("salary %q %v", a.Value, ok)
	}
	r.Answers.Custom = append([]profile.CustomAnswer{
		{Match: "(?i)tempo de experi[êe]ncia como sre", Answer: "Não tenho cargo formal de SRE; há um ano investigo incidentes em produção."},
		{Match: "(?i)tempo de experi[êe]ncia como sre", Answer: "Sem cargo de SRE"},
	}, r.Answers.Custom...)
	if err := r.Answers.Validate(); err != nil {
		t.Fatal(err)
	}
	q := "Possui quanto tempo de experiência como SRE?"
	a, ok, _ = r.Resolve(context.Background(), Field{Label: q, Kind: KindText, Required: true, MaxLen: 20})
	if !ok || a.Value != "Sem cargo de SRE" {
		t.Fatalf("short box: %q %v", a.Value, ok)
	}
	a, ok, _ = r.Resolve(context.Background(), Field{Label: q, Kind: KindText, Required: true})
	if !ok || !strings.HasPrefix(a.Value, "Não tenho") {
		t.Fatalf("no limit: %q %v", a.Value, ok)
	}
}

// TestGupyQuestions covers the company questions of a Gupy form: numbered,
// with a colon after the question mark, and "have you worked here?".
func TestGupyQuestions(t *testing.T) {
	sn := []string{"Sim", "Não"}
	cases := []struct {
		company, label string
		kind           Kind
		options        []string
		want           string
	}{
		{"Initech", "2. Você já trabalhou na Initech, Hooli ou Vandelay?: *", KindText, nil, "Não"},
		{"Initech", "Você trabalha na empresa Initech?", KindRadio, sn, "Não"},
		{"Betamax", "Você já trabalhou na Betamax?", KindText, nil, "Não"},
		{"Initech", "Você já trabalhou na Initech ou na Beta?", KindText, nil, "Sim"},
		{"Initech", "Have you ever worked for this company?", KindRadio, []string{"Yes", "No"}, "No"},
		// Not this company: the experience rules take it.
		{"Initech", "Você já trabalhou em startups?", KindRadio, sn, ""},
		{"Initech", "Alguém que trabalha nesta empresa indicou você para esta vaga?", KindRadio, sn, "Não"},
		{"Initech", "3. Possui plena experiência com Golang? *", KindText, nil, "Sim"},
		{"Initech", "1. Possui experiência com Kafka?", KindText, nil, "Não"},
	}
	for _, c := range cases {
		r := newResolver(t, Job{Company: c.company, Title: "Go Engineer"})
		a, ok, err := r.Resolve(context.Background(), Field{Label: c.label, Kind: c.kind, Options: c.options, Required: true})
		if err != nil {
			t.Fatal(err)
		}
		got := ""
		if ok {
			got = a.Value
		}
		if c.want == "" {
			if got == "Sim" || got == "Não" {
				if a.Source == "employer not in the profile" || strings.HasPrefix(a.Source, "employer in") {
					t.Errorf("%q: the employer rule answered %q", c.label, got)
				}
			}
			continue
		}
		if got != c.want {
			t.Errorf("%q: got %q (%s), want %q", c.label, got, a.Source, c.want)
		}
	}
}

func TestContractType(t *testing.T) {
	opts := []string{"CLT", "PJ - Pessoa Jurídica"}
	for _, c := range []struct{ job, want string }{{"pj", "PJ - Pessoa Jurídica"}, {"clt", "CLT"}, {"", ""}} {
		r := newResolver(t, Job{Company: "Acme", Title: "Go Developer", Contract: c.job})
		a, ok, err := r.Resolve(context.Background(), Field{Label: "Tipo de contrato *", Kind: KindRadio, Options: opts, Required: true})
		if err != nil {
			t.Fatal(err)
		}
		want := c.want
		if want == "" {
			// No contract on the job: the first one of answers.yaml.
			want = map[string]string{"clt": "CLT", "pj": "PJ - Pessoa Jurídica"}[strings.ToLower(r.Answers.Contracts[0])]
		}
		if !ok || a.Value != want {
			t.Errorf("job contract %q: got %q (%s, ok %v), want %q", c.job, a.Value, a.Source, ok, want)
		}
	}
}
