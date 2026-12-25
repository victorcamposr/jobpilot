// Package inbox reads the replies of companies from the mailbox, links each
// one to an application and tells what it says: a confirmation, a
// rejection or a next step the owner has to take, and decides what to do
// about it (Decide): open a confirmation link itself, leave it to the
// owner, or ignore it. It never answers an e-mail, and the only links it
// opens are the confirmation links of an Actor.
package inbox

import (
	"net/url"
	"regexp"
	"strings"
	"time"
)

// Kinds and steps; the same words are stored in the database.
const (
	KindConfirmation = "confirmation"
	KindRejection    = "rejection"
	KindNextStep     = "next_step"
	KindOther        = "other"

	StepForm     = "form"
	StepTest     = "test"
	StepSchedule = "schedule"
	StepDocument = "document"
	StepVerify   = "verify" // confirm an address, an account or an application by a link
	StepOther    = "other"
)

// Message is one e-mail as read from the mailbox.
type Message struct {
	Folder  string
	Sender  string // display name
	Address string // e-mail address, may be empty
	Subject string
	At      time.Time
	Text    string // body (or the list preview when the body was not read)
	Links   []Link
	Unread  bool
}

// Link is a link of the body with the text it shows.
type Link struct {
	Text string `json:"text"`
	URL  string `json:"url"`
}

// Verdict is what an e-mail says.
type Verdict struct {
	Kind     string
	Step     string // next_step only
	Ask      string // the sentence that asks for something (next_step) or explains the verdict
	Link     string // the link to act on (next_step)
	Deadline string
	// Decided is false when the rules could not tell; Kind is then the
	// rules' best guess and the LLM may be asked.
	Decided bool
	By      string // rule or llm
}

var accents = strings.NewReplacer(
	"á", "a", "à", "a", "â", "a", "ã", "a", "ä", "a",
	"é", "e", "è", "e", "ê", "e", "ë", "e",
	"í", "i", "ì", "i", "î", "i", "ï", "i",
	"ó", "o", "ò", "o", "ô", "o", "õ", "o", "ö", "o",
	"ú", "u", "ù", "u", "û", "u", "ü", "u",
	"ç", "c", "ñ", "n",
	"’", "'", "‘", "'",
)

// fold lower-cases s, drops accents and collapses spaces.
func fold(s string) string {
	return strings.Join(strings.Fields(accents.Replace(strings.ToLower(s))), " ")
}

func re(s string) *regexp.Regexp { return regexp.MustCompile(`(?i)` + s) }

// The patterns run on folded text (lower case, no accents).
var (
	rejectionRe = re(`\b(nao (seguiremos|vamos seguir|iremos seguir|daremos (seguimento|continuidade)|avancaremos|vamos avancar)|` +
		`(optamos|decidimos|escolhemos) (por )?(seguir|prosseguir|avancar|dar continuidade) com (outr|(os )?(perfis|candidat[oa]s|pessoas) (que|mais|cuj))|` +
		`(neste|nesse|no) momento,? (seguimos|estamos seguindo|seguiremos|vamos seguir) com (outr|(os )?(perfis|candidat[oa]s|pessoas) (que|mais|cuj))|` +
		`(decidimos|optamos) (por )?nao (seguir|avancar|prosseguir|dar continuidade)|` +
		`seu perfil nao (foi selecionado|seguira|avancara)|nao foi selecionad[oa]|nao foi aprovad[oa]|` +
		`(processo( seletivo)?|vaga) (ja )?(foi |esta )?(encerrad|cancelad|congelad)|vaga (ja )?foi preenchida|` +
		`(not|won't|will not) (be )?(moving|move) forward|not (to )?(proceed|progress)(ing)? (further )?with your|` +
		`decided to (move|go|proceed) forward with (other|another)|(pursue|pursuing) other candidates|` +
		`(other|another) candidates? (whose|who)|regret to inform|position has (been filled|closed)|` +
		`role has (been filled|closed)|unable to (move forward|offer you)|not been selected|were not selected|` +
		`no longer (considering|under consideration)|have filled (the|this) (position|role))`)
	// softRejectionRe ("infelizmente") decides only next to an application.
	softRejectionRe = re(`\b(infelizmente|unfortunately|lamentamos|we are sorry to)\b`)
	applicationRe   = re(`\b(candidatura|aplicacao|processo seletivo|vaga|application|candidacy|position|role|applied|candidat)`)

	confirmationRe = re(`\b(recebemos (a )?sua (candidatura|inscricao|aplicacao)|(sua )?candidatura (foi )?(enviada|recebida|registrada|realizada|confirmada)|` +
		`inscricao (foi )?(realizada|confirmada|recebida)|obrigad[oa] (por|pela) (se candidatar|sua candidatura|candidatar|seu interesse|sua inscricao|aplicar)|` +
		`(thank you|thanks) (so much )?for (applying|your application|(expressing )?(your )?interest|submitting)|` +
		`(thrilled|happy|glad|pleased) to (have )?receive(d)? your application|confirm (that )?we (have )?received your application|` +
		`confirmar que recebemos sua candidatura|` +
		`(we('ve| have)|has been) received your application|application (has been |was )?(received|submitted|sent)|` +
		`your application (to|for) .{1,80} (has been|was) (received|submitted|sent)|we got your application|application confirmation)`)

	// nextStepRe marks a message that asks for an action now.
	nextStepRe = re(`\b(proxima etapa|proximas etapas|proximo passo|proximos passos|next step|next steps|siguiente paso|siguientes pasos|` +
		`avancou para|avancar para a proxima|voce foi selecionad|you('ve| have) been selected|` +
		`(gostariamos de (te )?convidar|convidamos voce|convidar voce|te convidar) (a|para) (uma|um|a|o|participar|realizar|fazer|agendar|seguir)|` +
		`invite you to (a |an |the |our )?(interview|conversation|call|chat|next|technical|coding|test|assessment|complete|take|schedule|meet)|` +
		`you('re| are) invited to (a |an |the )?(interview|call|chat|next|technical|test|assessment))`)

	testRe = re(`\b(teste (tecnico|online|pratico|de (logica|perfil|ingles|conhecimento))|desafio (tecnico|pratico)|case (tecnico|pratico)|` +
		`avaliacao (tecnica|online)|technical (test|assessment|challenge|exercise)|coding (challenge|test|assessment|exercise)|` +
		`take[- ]home|online assessment|assessment|hackerrank|codility|codesignal|coderbyte|testgorilla|devskiller|` +
		`qualified\.io|hackerearth|teste comportamental|teste de personalidade|prueba tecnica|` +
		`fit cultural|cultural fit|culture fit|teste (de )?(perfil|cultural|disc)|personality (test|assessment)|mapeamento (de perfil|comportamental))`)
	scheduleRe = re(`\b(agendar|agende|agendamento|marcar (uma|um|a) (conversa|entrevista|call|bate)|` +
		`entrevista|interview|schedule|book (a|your) (time|slot|call|interview)|calendly|` +
		`sua disponibilidade|your availability|horarios? disponiveis|bate[- ]papo|phone screen|screening call|chat with|` +
		`ligacao|telefonema|phone call|quick call|llamada)`)
	formRe = re(`\b(formulario|questionario|preencha|preencher o|complete (the|your|this) (form|questionnaire|profile|application)|` +
		`fill (out|in) (the|this|a)|questionnaire|typeform|google forms|forms\.gle|docs\.google\.com/forms|` +
		`complete (seu|o) (cadastro|perfil))`)
	documentRe = re(`\b(documentos (necessarios|solicitados|pendentes|para (a )?admissao)|envio (dos|de) documentos|` +
		`envie (seu|sua|seus|suas|os|as|o|a) (rg|cpf|documento|comprovante|portfolio|carteira|certificado|diploma)|` +
		`carteira de trabalho|send (us )?(your|the|a copy of your) (documents|id|passport|portfolio|references|certificate)|` +
		`upload (your|the) (documents|id|passport)|background check|(provide|share) (your )?references|referencias profissionais)`)

	// conditionalRe softens a next-step phrase inside a confirmation ("if
	// your profile matches, we will contact you for an interview").
	conditionalRe = re(`\b(caso (seu perfil|voce seja)|se (seu perfil|voce for selecionad|houver)|entraremos em contato|` +
		`if (your (profile|experience|background|skills)|you are selected|selected|we (decide|think)|there is a match)|` +
		`we('ll| will) (be in touch|reach out|contact you|get back)|our team will review|vamos analisar|iremos analisar|` +
		`em breve (entraremos|retornaremos)|entrar(a|ao|emos) em contato|(will|who will|they will|they'll) (contact|reach out)|contact you directly)`)

	// testLinkRe: a link to a known test or scheduling tool decides alone.
	testHostRe     = re(`(hackerrank|codility|codesignal|coderbyte|testgorilla|devskiller|qualified\.io|hackerearth|codingame|alooba|mettl|vervoe)`)
	scheduleHostRe = re(`(calendly\.com|cal\.com|goodtime\.io|calendar\.app\.google|outlook\.office\.com/bookwithme|zcal\.co|savvycal|chilipiper|youcanbook\.me)`)
	formHostRe     = re(`(typeform\.com|forms\.gle|docs\.google\.com/forms|form\.jotform|surveymonkey|tally\.so)`)

	// salaryRe is a direct question about pay: the owner answers it.
	salaryRe = re(`\b(pretensao salarial|expectativa salarial|expectativa de (remuneracao|salario)|salary expectations?|` +
		`expected salary|compensation expectations?|desired salary|pretension salarial|expectativa de sueldo)`)

	// verifyRe asks to confirm an address, an account or an application by
	// a link (pt, en, es).
	verifyRe = re(`\b((confirm(e|ar)|verifi(que|car)|valid(e|ar)) (o |seu |sua |o seu |a sua )?(endereco de )?e-?mail|` +
		`(confirmacao|verificacao|validacao) (do |de )?(seu )?(endereco de )?e-?mail|` +
		`(ative|ativar|ativacao d[ae]) (a |sua |a sua )?conta|confirm(e|ar) (a |sua |a sua )?(candidatura|inscricao)|` +
		`(confirm|verify|validate) (your |the |this )?(e-?mail|email address|e-?mail address|account|application)|` +
		`activate (your )?account|account activation|e-?mail (verification|confirmation)|verification (link|e-?mail)|` +
		`(confirma|confirmar|verifica|verificar|valida|validar) (tu |su )?(correo|e-?mail|direccion de correo|cuenta|postulacion|candidatura)|` +
		`activa(r)? (tu |su )?cuenta)`)
	// verifyLinkRe marks the link (by its text or address) that confirms.
	verifyLinkRe = re(`(confirm|verif|activat|ativa|activa|validat|valida)`)
	// resetRe: a password reset or a sign-in code is no confirmation.
	resetRe = re(`\b(redefin(ir|icao de|a) (sua )?senha|reset (your )?password|password reset|restablecer (tu )?contrasena|` +
		`codigo de (verificacao|seguranca|acesso)|verification code|security code|one-time (code|password)|codigo de verificacion)`)

	deadlineRe = re(`\b(prazo|ate (o dia |dia )?\d{1,2}(/\d{1,2})?|ate (amanha|segunda|terca|quarta|quinta|sexta|sabado|domingo)|` +
		`em ate \d+ (dias|horas)|dentro de \d+ (dias|horas)|deadline|due (by|date|on)|within \d+ (days|hours)|` +
		`by (monday|tuesday|wednesday|thursday|friday|saturday|sunday|tomorrow|end of)|expires?|expira|valid (for|until))`)
)

// Classify reads an e-mail by its text. Subject and body are both used.
func Classify(m Message) Verdict { return ClassifyFor(m, "") }

// ClassifyFor is Classify for an e-mail linked to an application: the job
// title, when given, counts as hiring context (see hiringContext).
func ClassifyFor(m Message, jobTitle string) Verdict {
	v := classify(m)
	if v.Kind == KindNextStep && v.Step != StepVerify && !hiringContext(m, jobTitle) {
		// "Uma ligação introdutória com seu treinador": the marketing of
		// a company applied to asks for a call too, with no word of a
		// hiring process.
		return Verdict{Kind: KindOther, Decided: true, By: "rule",
			Ask: "asks for a " + v.Step + " step with no word of a hiring process"}
	}
	return v
}

var (
	// processRe names a hiring process: an application, a job, a
	// selection, a recruiter.
	processRe = re(`\b(candidatura|candidat|aplicacao|processo seletivo|selecao|recrut|application|applied|applying|` +
		`recruit|hiring)`)
	// roleRe names a job or an interview; a newsletter can say these too,
	// so they count only outside marketing.
	roleRe = re(`\b(vaga|position|role|entrevista|interview)\b`)
	// marketingHostRe is the sending subdomain of a newsletter.
	marketingHostRe = re(`@(mail|email|e-mail|news|newsletter|marketing|mkt|promo|info|comunicacao|campaign)s?\.`)
)

// marketing reports whether an e-mail looks like a newsletter: a link to
// unsubscribe, or a sender on a mailing subdomain, and no hiring platform
// behind it.
func marketing(m Message) bool {
	if PlatformOf(m.Address) != "" {
		return false
	}
	if marketingHostRe.MatchString(m.Address) {
		return true
	}
	for _, l := range m.Links {
		if unsubscribeRe.MatchString(fold(l.Text)) || unsubscribeRe.MatchString(l.URL) {
			return true
		}
	}
	return false
}

var unsubscribeRe = re(`(unsubscribe|descadastr|cancelar.{0,10}inscri|optout|opt-out|darse de baja)`)

// hiringContext reports whether an e-mail is about a hiring process: it
// names an application or a selection, a next step of a process, the job
// title, or comes from (or links to) a hiring platform or a test tool. In
// a newsletter, "vaga", "role" or "interview" alone are not enough.
func hiringContext(m Message, jobTitle string) bool {
	all := fold(m.Subject) + " . " + fold(m.Text)
	if PlatformOf(m.Address) != "" || processRe.MatchString(all) || nextStepRe.MatchString(all) {
		return true
	}
	if t := fold(jobTitle); len(t) >= 4 && strings.Contains(all, t) {
		return true
	}
	for _, l := range m.Links {
		if testHostRe.MatchString(l.URL) {
			return true
		}
		if p := platformOfURL(l.URL); p != "" && p != "linkedin" {
			return true
		}
	}
	return !marketing(m) && roleRe.MatchString(all)
}

// farewellRe is a wish for the reader's own next steps, which asks nothing.
var farewellRe = re(`\b(sucesso|(boa|muita) sorte|(all the |the )?best( of luck)?|good luck|success|exitos?)\b[^.!?;]{0,40}` +
	`\b(proxim[oa]s (passos|etapas)|next steps?|siguientes pasos)`)

func classify(m Message) Verdict {
	subject := fold(m.Subject)
	body := farewellRe.ReplaceAllString(fold(m.Text), " ")
	all := subject + " . " + body
	v := Verdict{By: "rule"}

	step, stepStrong := stepOf(m, subject, body)
	rejected := rejectionRe.MatchString(all) ||
		(softRejectionRe.MatchString(all) && applicationRe.MatchString(all) && step == "")
	confirmed := confirmationRe.MatchString(all)

	verify := !rejected && verifyLink(m.Links) != "" && verifyRe.MatchString(all) && !resetRe.MatchString(all) &&
		!(stepStrong && (step == StepTest || step == StepSchedule))

	switch {
	case verify:
		// Before the confirmation: "confirm your application" with a
		// link to click is a step, not a receipt.
		v.Kind, v.Step, v.Decided = KindNextStep, StepVerify, true
		step = StepVerify
	case rejected && step == "":
		v.Kind, v.Decided = KindRejection, true
		v.Ask = sentenceWith(m.Text, rejectionRe, softRejectionRe)
	case rejected:
		// Both: "unfortunately the test link expired, schedule again".
		v.Kind = KindRejection
	case step != "" && (stepStrong || !confirmed):
		v.Kind, v.Step, v.Decided = KindNextStep, step, true
	case step != "":
		// A confirmation that talks about later steps.
		v.Kind, v.Step = KindConfirmation, ""
	case confirmed:
		v.Kind, v.Decided = KindConfirmation, true
	default:
		v.Kind = KindOther
	}
	if v.Kind == KindNextStep || (!v.Decided && step != "") {
		fillStep(&v, m, step)
	}
	return v
}

// stepOf finds the action asked for. strong is true when a link to a known
// tool or a direct "next step" phrase not softened by a condition says so.
func stepOf(m Message, subject, body string) (step string, strong bool) {
	for _, l := range m.Links {
		switch {
		case testHostRe.MatchString(l.URL):
			return StepTest, true
		case scheduleHostRe.MatchString(l.URL):
			return StepSchedule, true
		case formHostRe.MatchString(l.URL):
			return StepForm, true
		}
	}
	all := subject + " . " + body
	direct := nextStepRe.MatchString(all) && !conditionalRe.MatchString(all)
	conditional := conditionalRe.MatchString(all)
	// "Next steps" in the subject of a mail that only promises contact
	// is a confirmation; a test or an interview in the subject is not.
	inSubject := (nextStepRe.MatchString(subject) && !conditional) || testRe.MatchString(subject) || scheduleRe.MatchString(subject)
	for _, c := range []struct {
		re   *regexp.Regexp
		step string
	}{{testRe, StepTest}, {scheduleRe, StepSchedule}, {formRe, StepForm}, {documentRe, StepDocument}} {
		if !c.re.MatchString(all) {
			continue
		}
		// An action word alone inside a conditional sentence is no step.
		if conditional && !c.re.MatchString(subject) && !direct {
			continue
		}
		return c.step, direct || inSubject || c.re.MatchString(subject)
	}
	switch {
	case direct:
		return StepOther, true
	case salaryRe.MatchString(all):
		return StepOther, true
	case nextStepRe.MatchString(subject):
		return StepOther, !conditional
	}
	return "", false
}

// verifyLink returns the first link whose text or address says it
// confirms, or "".
func verifyLink(links []Link) string {
	for _, l := range links {
		u, err := url.Parse(l.URL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || skipLinkRe.MatchString(l.URL) {
			continue
		}
		if verifyLinkRe.MatchString(fold(l.Text)) || verifyLinkRe.MatchString(strings.ToLower(u.Host+u.Path)) {
			return l.URL
		}
	}
	return ""
}

func stepRe(step string) *regexp.Regexp {
	switch step {
	case StepTest:
		return testRe
	case StepSchedule:
		return scheduleRe
	case StepForm:
		return formRe
	case StepDocument:
		return documentRe
	case StepVerify:
		return verifyRe
	}
	return nextStepRe
}

// fillStep sets what is asked, the link and the deadline.
func fillStep(v *Verdict, m Message, step string) {
	v.Ask = sentenceWith(m.Text, stepRe(step), nextStepRe)
	if v.Ask == "" {
		v.Ask = strings.TrimSpace(m.Subject)
	}
	v.Link = ActionLink(m.Links, step)
	v.Deadline = sentenceWith(m.Text, deadlineRe)
	if v.Deadline == v.Ask && !deadlineRe.MatchString(fold(v.Ask)) {
		v.Deadline = ""
	}
}

var sentenceSplit = regexp.MustCompile(`(?m)([.!?;]\s+|\n+)`)

// sentenceWith returns the first sentence of text (up to 240 characters)
// that matches one of the patterns on its folded form.
func sentenceWith(text string, res ...*regexp.Regexp) string {
	parts := sentenceSplit.Split(text, -1)
	for _, r := range res {
		for _, p := range parts {
			p = strings.Join(strings.Fields(p), " ")
			if len(p) < 8 {
				continue
			}
			if r.MatchString(fold(p)) {
				return cut(p, 240)
			}
		}
	}
	return ""
}

func cut(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return strings.TrimSpace(string(r[:n-1])) + "…"
}

var (
	// skipLinkRe drops links nobody acts on.
	skipLinkRe = re(`(unsubscribe|descadastr|cancelar.{0,10}inscri|optout|opt-out|privacy|privacidade|preferences|preferencias|` +
		`linkedin\.com/(comm/)?(in|company|feed|mypreferences)|facebook\.com|instagram\.com|twitter\.com|x\.com/|youtube\.com|` +
		`/help|/ajuda|termos|terms|mailto:|tel:|apps\.apple|play\.google|aka\.ms|go\.microsoft)`)
	actionTextRe = re(`\b(comecar|iniciar|inicie|acessar|acesse|responder|responda|agendar|agende|escolher horario|clique aqui|` +
		`fazer o teste|realizar|continuar|ver etapa|ver detalhes|preencher|enviar documentos|start|begin|take|open|access|` +
		`schedule|book|pick a time|complete|continue|click here|view|respond|submit|upload)`)
)

// ActionLink picks the link the owner acts on: a known tool first, then a
// link whose text says what to do, then the first link that is not a
// footer link. Empty when there is none.
func ActionLink(links []Link, step string) string {
	if step == StepVerify {
		if l := verifyLink(links); l != "" {
			return l
		}
	}
	var host *regexp.Regexp
	switch step {
	case StepTest:
		host = testHostRe
	case StepSchedule:
		host = scheduleHostRe
	case StepForm:
		host = formHostRe
	}
	var useful []Link
	for _, l := range links {
		u, err := url.Parse(l.URL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || skipLinkRe.MatchString(l.URL) {
			continue
		}
		useful = append(useful, l)
	}
	if host != nil {
		for _, l := range useful {
			if host.MatchString(l.URL) {
				return l.URL
			}
		}
	}
	for _, l := range useful {
		if actionTextRe.MatchString(fold(l.Text)) {
			return l.URL
		}
	}
	for _, l := range useful {
		if stepRe(step).MatchString(fold(l.Text + " " + l.URL)) {
			return l.URL
		}
	}
	if len(useful) > 0 {
		return useful[0].URL
	}
	return ""
}
