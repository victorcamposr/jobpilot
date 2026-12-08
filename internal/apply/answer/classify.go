package answer

import (
	"regexp"
	"strings"
)

// Category groups the questions answered by policy rather than by a fact.
type Category string

const (
	CatNone      Category = ""
	CatConsent   Category = "consent"   // privacy/LGPD, data processing, recording, terms: accept
	CatMarketing Category = "marketing" // newsletters, talent pools, future jobs: leave unchecked
	CatDiversity Category = "diversity" // self-identification: "prefer not to say" or empty
	CatOpenText  Category = "open_text" // "why us", "tell us about yourself": LLM from facts
)

var (
	consentQ = regexp.MustCompile(`\b(i agree|agree\b|confirm (that )?(you|i) (have )?read|confirme (que )?(leu|li)|consent|consinto|consentimento|acknowledge|privacy|privacidade|concordo|aceito|autorizo|i authori[sz]e|li e|termos|terms|lgpd|gdpr|data (processing|protection)|tratamento (de|dos) (meus )?dados|politica de|aviso de privacidade|record(ed|ing)?|gravac|gravad|gravar)`)
	// Consent that only asks permission to send something later.
	marketingQ   = regexp.MustCompile(`(future (job )?opportunit|other (job )?opportunit|talent (community|pool|network)|banco de talentos|newsletter|marketing|receber (novidades|comunicac|vagas|ofertas)|keep me (updated|informed)|contact (me|you) about|about (future )?job opportunities|sobre (futuras )?(vagas|oportunidades)|job alerts|alertas de vagas|\bsms\b|whatsapp messages|text messages|promoc|ofertas de parceiros|partner offers)`)
	diversityQ   = regexp.MustCompile(`\b(gender|genero|sexo|race|raca|\bcor\b|ethnic|ethnicity|etnia|etnico|veteran|disability|disabilities|deficiencia|pcd|hispanic|latino|latinx|sexual orientation|orientacao sexual|transgender|transgenero|trans\b|lgbt|identidade de genero|gender identity|underrepresented|sub-?representad|minorit|diversity group|grupo de diversidade|self.?identif|autodeclar|autoidentific|neurodiver|neurodivergen)`)
	openTextQ    = regexp.MustCompile(`^(why|por que|porque|pq)\b|^qual (o |a |e o |e a )?(seu |sua )?(motivo|razao|motivacao)|^what made you|^o que (te|mais te|voce)|^what (excites|motivates|interests|attracts|makes you|draws)|why (do|would) you (want|like)|why are you (interested|applying)|why (this|our) (company|role|position)|tell us (a (little|bit) )?about (yourself|you)|introduce yourself|describe yourself|fale (um pouco )?(mais )?sobre (voce|vc|si)|conte(-nos| para nos| pra gente| um pouco)|apresente-se|sua motivacao|your motivation|motivation|motivacao|interesse (na|pela) (vaga|empresa|oportunidade)|what are you looking for|o que voce (busca|procura)|cover letter|carta de apresentacao|motivation letter`)
	acceptOption = regexp.MustCompile(`^(yes|sim|i agree|agree|i consent|consent|i accept|accept|aceito|concordo|autorizo|eu (aceito|concordo|autorizo|consinto)|i understand and (provide|give|agree)|i have read|li e|ok\b)`)
	refuseOption = regexp.MustCompile(`(\bnot\b|\bnao\b|\bno\b|opt.?out|decline|don'?t|do not|nao (aceito|concordo|autorizo)|recuso)`)
)

// Classify puts a question in one of the policy categories.
func Classify(label string, kind Kind, options []string) Category {
	q := Fold(label)
	text := q
	if kind == KindCheckbox && len(options) == 1 {
		text += " " + Fold(options[0])
	}
	if kind == KindFile {
		return CatNone
	}
	singleBox := kind == KindCheckbox && len(options) <= 1
	choice := kind.Choice() || kind == KindCombobox
	switch {
	case marketingQ.MatchString(text) && (singleBox || choice):
		return CatMarketing
	case consentQ.MatchString(text) && (singleBox || (choice && pickAccept(options) >= 0)):
		return CatConsent
	case diversityQ.MatchString(q):
		return CatDiversity
	case (kind == KindText || kind == KindTextarea) && openTextQ.MatchString(q):
		return CatOpenText
	}
	return CatNone
}

// IsOpenText reports whether a text question asks for the candidate's own
// words (motivation, introduction, cover letter).
func IsOpenText(label string, kind Kind) bool {
	return Classify(label, kind, nil) == CatOpenText
}

// motivationQ asks why the candidate wants this job or company, not what
// they know: "why do you want to join us?", "o que te motivou?".
var motivationQ = regexp.MustCompile(`^(why|por que|porque|pq)\b.*\b(join|work|apply|applying|interested|want|choose|chose|us|here|company|role|position|team|quer|gostaria|deseja|trabalhar|fazer parte|juntar|candidat\w*|interess\w*|empresa|vaga|time|equipe|aqui|nos)\b|^qual (o |a |e o |e a )?(seu |sua )?(motivo|razao|motivacao)|^what (excites|motivates|interests|attracts|draws|made you)|^o que (te|mais te) (motiv|atrai|fez|levou|interess|empolga|anima)|why (do|would) you (want|like) to (join|work)|why are you (interested|applying)|why (this|our) (company|role|position|team)|why us\b|sua motivacao|your motivation|^motivation|^motivacao|interesse (na|pela) (vaga|empresa|oportunidade)`)

// IsMotivation reports whether a question asks why the candidate wants the
// job: answered from the job text and the facts, never from a fact alone.
func IsMotivation(label string) bool {
	return motivationQ.MatchString(Fold(label))
}

// IsLocation reports whether a question asks where the candidate lives.
func IsLocation(label string) bool {
	q := questionText(Fold(label))
	return locationQ.MatchString(q) && !countryQ.MatchString(q)
}

// pickAccept returns the option that accepts (yes, I agree), or -1.
func pickAccept(options []string) int {
	for i, o := range options {
		f := Fold(o)
		if acceptOption.MatchString(f) && !refuseOption.MatchString(strings.TrimPrefix(f, "no ")) {
			return i
		}
	}
	return -1
}

// pickRefuse returns the option that declines (no, opt out), or -1.
func pickRefuse(options []string) int {
	for i, o := range options {
		f := Fold(o)
		if IsNo(o) || (refuseOption.MatchString(f) && !acceptOption.MatchString(f)) {
			return i
		}
	}
	return -1
}

// policy answers consent, marketing and diversity questions.
func (r *Resolver) policy(f Field, q string, _ Lang) (Answer, bool) {
	switch Classify(f.Label, f.Kind, f.Options) {
	case CatConsent:
		if f.Kind == KindCheckbox && len(f.Options) <= 1 {
			a := Answer{Check: true, Source: "consent"}
			if len(f.Options) == 1 {
				a.Values = []string{f.Options[0]}
			}
			return a, true
		}
		if i := pickAccept(f.Options); i >= 0 {
			return Answer{Value: f.Options[i], Source: "consent"}, true
		}
	case CatMarketing:
		if !f.Required {
			return Answer{Skip: true, Source: "marketing opt-in"}, true
		}
		if i := pickRefuse(f.Options); i >= 0 {
			return Answer{Value: f.Options[i], Source: "marketing opt-in: declined"}, true
		}
	case CatDiversity:
		// A custom answer (PcD, for one) has already had its turn.
		if i := PickDecline(f.Options); i >= 0 {
			return Answer{Value: f.Options[i], Source: "diversity: prefer not to say"}, true
		}
		if !f.Required {
			return Answer{Skip: true, Source: "diversity: left empty"}, true
		}
	}
	return Answer{}, false
}
