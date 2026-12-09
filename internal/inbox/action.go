package inbox

import (
	"net/url"
	"strings"

	"github.com/victorcamposr/jobpilot/internal/store"
)

// Actions on an e-mail (the same words are stored in the database).
const (
	ActConfirm = store.ActionConfirm // jobpilot opens the confirmation link itself
	ActOwner   = store.ActionOwner   // only the owner can do it; the link is never opened
	ActIgnore  = store.ActionIgnore  // not worth the owner's time
)

// Reasons of an action, in a few English words (the report translates
// them).
const (
	ReasonGig           = "gig or hourly task"
	ReasonMarketing     = "newsletter or marketing"
	ReasonPush          = "generic push to complete the profile"
	ReasonConfirm       = "e-mail confirmation"
	ReasonUnknownLink   = "confirmation link on an unknown site"
	ReasonAIInterview   = "AI or video interview: opening the link may start it"
	ReasonInterview     = "interview or call to schedule"
	ReasonCultureTest   = "culture or personality test"
	ReasonLogicTest     = "logic test"
	ReasonTechnicalTest = "technical test"
	ReasonSalary        = "salary question"
	ReasonForm          = "form asking for information"
	ReasonDocuments     = "documents to send"
	ReasonNextStep      = "next step"
)

// Action is what to do about an e-mail.
type Action struct {
	Kind   string // Act* constant, "" when there is nothing to do (a receipt, a rejection)
	Reason string // Reason* constant
	Link   string // confirm: the link to open
}

// The patterns run on folded text (lower case, no accents).
var (
	// gigMailRe mirrors the gig filter of the matcher (internal/match) and
	// adds what such offers say in an e-mail.
	gigMailRe = re(`(\bai trainer\b|\btrainer\b.*\b(ai|llm)\b|\$\s?\d+(\.\d+)?\s?(/|per|an|a)\s?(hr|hour)\b|\bper hour\b|` +
		`\b(annotator|data label(l)?ing|rater)\b|\bhourly (rate|pay|contract|freelance|gig)|\bfreelance (opportunit|project|gig|task)|` +
		`\bgigs?\b|\bai (training|tutor)|\btrain(ing)? (ai|llm) models?|\bpor hora\b|\bpaid (task|survey)s?\b)`)
	// marketingRe marks a newsletter or an ad by its subject.
	marketingRe = re(`\b(newsletter|webinar|e-?book|podcast|blog|dicas|tips (for|to)|black friday|cyber monday|desconto|discount|` +
		`\d+% off|promocao|vagas (recomendadas|para voce|que combinam)|novas vagas|new jobs|jobs (for you|you may like)|` +
		`recommended jobs|oportunidades para voce|job alert|alerta de vagas|empleos recomendados)\b`)
	// pushRe is the generic "complete your profile" nudge of a job board
	// or a large recruiter.
	pushRe = re(`\b(complete (o |a |seu |sua )?(1o|1º|1a|1ª|primeiro|primeira) (passo|etapa)|` +
		`(complete|completar|finalize|atualize) (o |seu |sua )?(perfil|cadastro|curriculo)|perfil (esta )?incompleto|` +
		`aumente (as )?suas chances|(increase|boost|improve) your chances|stand out (to|from)|destaque-se|` +
		`complete your (profile|resume)|finish (setting up )?your profile|your profile is incomplete|update your (profile|resume)|` +
		`completa tu (perfil|cv)|aumenta tus (posibilidades|oportunidades)|actualiza tu (perfil|cv))`)

	aiInterviewRe = re(`\b(entrevista (com|por|via|usando) (a |uma |nossa )?(ia|inteligencia artificial)|` +
		`entrevista (virtual|assincrona|gravada|em video|por video)|video ?entrevista|ai[- ]?(powered |led )?interview|` +
		`interview with (our )?ai|ai interviewer|(video|async|asynchronous|one-way|recorded) (video )?interview|` +
		`entrevista con (ia|inteligencia artificial)|entrevista (por|en) video)`)
	aiInterviewHostRe = re(`(hirevue|sparkhire|myinterview|willo\.video|hireflix|vidcruiter|interviewer\.ai|sapia\.ai|apriora|` +
		`micro1|mercor|ribbon\.ai|hirelogic|talentmind)`)
	cultureRe = re(`\b(fit cultural|cultural fit|culture fit|teste (de )?(perfil|personalidade|comportamental|cultural|disc)|` +
		`personality (test|assessment|questionnaire)|behaviou?ral (assessment|test)|mapeamento (de perfil|comportamental)|` +
		`avaliacao comportamental|prueba (de personalidad|psicometrica)|psychometric|psicometric)`)
	logicRe = re(`\b((teste|prova|avaliacao|test|prueba) (de )?(logica|raciocinio|logic|razonamiento)|logical reasoning|` +
		`cognitive (test|assessment)|aptitude test)`)
)

// atsDomains are hiring platforms whose confirmation links jobpilot may
// open. LinkedIn is left out: its confirmations are about the account.
var atsDomains = []string{
	"greenhouse.io", "ashbyhq.com", "lever.co", "inhire.app", "inhire.com.br", "gupy.io", "gupy.com.br",
	"workable.com", "smartrecruiters.com", "myworkdayjobs.com", "myworkday.com", "icims.com", "jobvite.com",
	"recruitee.com", "breezy.hr", "teamtailor.com", "bamboohr.com", "personio.de", "personio.com", "kenoby.com",
	"solides.com.br", "solides.jobs", "pandape.com.br", "infojobs.com.br", "vagas.com.br", "catho.com.br",
	"recrutei.com.br", "quickin.io", "abler.com.br", "taleo.net", "successfactors.com", "jazzhr.com",
	"applytojob.com", "pinpointhq.com", "comeet.com", "hiringroom.com", "factorialhr.com", "dover.com",
}

// freeMail are mailbox providers: the same domain says nothing about who
// sent the e-mail.
var freeMail = map[string]bool{
	"gmail.com": true, "outlook.com": true, "hotmail.com": true, "live.com": true, "yahoo.com": true,
	"icloud.com": true, "proton.me": true, "protonmail.com": true, "uol.com.br": true, "bol.com.br": true,
}

// baseDomain is the registrable part of a host: the last two labels, or
// three under a country's com/net/org ("a.b.com.br" gives "b.com.br").
func baseDomain(host string) string {
	labels := strings.Split(strings.TrimSuffix(strings.ToLower(host), "."), ".")
	n := 2
	if len(labels) >= 3 && len(labels[len(labels)-1]) == 2 {
		switch labels[len(labels)-2] {
		case "com", "net", "org", "gov", "edu", "co":
			n = 3
		}
	}
	if len(labels) < n {
		return strings.Join(labels, ".")
	}
	return strings.Join(labels[len(labels)-n:], ".")
}

// TrustedLink tells whether jobpilot may open a confirmation link: one on
// a known hiring platform, or, for an e-mail linked to an application, on
// the domain the e-mail came from.
func TrustedLink(raw, address string, linked bool) bool {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.User != nil {
		return false
	}
	host := strings.ToLower(u.Hostname())
	if host == "" || skipLinkRe.MatchString(raw) || baseDomain(host) == "linkedin.com" {
		return false
	}
	for _, d := range atsDomains {
		if host == d || strings.HasSuffix(host, "."+d) {
			return true
		}
	}
	at := strings.LastIndexByte(address, '@')
	if !linked || at < 0 {
		return false
	}
	from := baseDomain(address[at+1:])
	return !freeMail[from] && strings.Contains(from, ".") && baseDomain(host) == from
}

// Decide tells what to do about a classified e-mail. Rules only, so the
// same e-mail always gets the same action: a next step goes to the owner
// unless a rule says it is a confirmation link jobpilot can open or noise
// to ignore; a receipt or a rejection needs nothing; any other e-mail is
// only checked for noise.
func Decide(m Message, v Verdict, match Match) Action {
	subject := fold(m.Subject)
	all := subject + " . " + fold(m.Text)
	switch v.Kind {
	case KindConfirmation, KindRejection:
		return Action{}
	case KindNextStep:
	default:
		if a, ok := noise(m, v, match, subject, all); ok {
			return a
		}
		return Action{}
	}
	if gigMailRe.MatchString(all) {
		return Action{Kind: ActIgnore, Reason: ReasonGig}
	}
	if v.Step == StepVerify {
		link := v.Link
		if link == "" {
			link = verifyLink(m.Links)
		}
		if link != "" && TrustedLink(link, m.Address, match.Job != nil) {
			return Action{Kind: ActConfirm, Reason: ReasonConfirm, Link: link}
		}
		return Action{Kind: ActOwner, Reason: ReasonUnknownLink}
	}
	if a, ok := noise(m, v, match, subject, all); ok {
		return a
	}
	return Action{Kind: ActOwner, Reason: ownerReason(m, v, all)}
}

// noise finds an e-mail not worth the owner's time: a gig, a newsletter, or
// a generic nudge that names no job, no deadline and no test or interview
// tool.
func noise(m Message, v Verdict, match Match, subject, all string) (Action, bool) {
	switch {
	case gigMailRe.MatchString(all):
		return Action{Kind: ActIgnore, Reason: ReasonGig}, true
	case marketingRe.MatchString(subject) && !specific(m, v, match, all):
		return Action{Kind: ActIgnore, Reason: ReasonMarketing}, true
	case pushRe.MatchString(all) && !specific(m, v, match, all):
		return Action{Kind: ActIgnore, Reason: ReasonPush}, true
	}
	return Action{}, false
}

// specific tells whether an e-mail is about one step of one application: it
// has a deadline, links to a test or scheduling tool, or names the title of
// the application it is linked to.
func specific(m Message, v Verdict, match Match, all string) bool {
	if v.Deadline != "" {
		return true
	}
	for _, l := range m.Links {
		if testHostRe.MatchString(l.URL) || scheduleHostRe.MatchString(l.URL) || aiInterviewHostRe.MatchString(l.URL) {
			return true
		}
	}
	return match.Job != nil && titleNamed(match.Job.Title, all)
}

// titleNamed tells whether text names a job title: its distinctive words,
// two of them at least when it has two.
func titleNamed(title, text string) bool {
	hay := strings.Join(words(text), " ")
	want, hits := 0, 0
	seen := map[string]bool{}
	for _, w := range words(title) {
		if len(w) < 3 || titleNoise[w] || seen[w] {
			continue
		}
		seen[w] = true
		want++
		if containsWords(hay, w) {
			hits++
		}
	}
	return want > 0 && hits >= min(want, 2)
}

// ownerReason says in a few words what the owner has to do.
func ownerReason(m Message, v Verdict, all string) string {
	for _, l := range m.Links {
		if aiInterviewHostRe.MatchString(l.URL) {
			return ReasonAIInterview
		}
	}
	switch {
	case aiInterviewRe.MatchString(all):
		return ReasonAIInterview
	case cultureRe.MatchString(all):
		return ReasonCultureTest
	case logicRe.MatchString(all):
		return ReasonLogicTest
	case v.Step == StepTest:
		return ReasonTechnicalTest
	case salaryRe.MatchString(all):
		return ReasonSalary
	case v.Step == StepSchedule:
		return ReasonInterview
	case v.Step == StepForm:
		return ReasonForm
	case v.Step == StepDocument:
		return ReasonDocuments
	}
	return ReasonNextStep
}
