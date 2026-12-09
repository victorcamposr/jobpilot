package resume

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// The summary speaks like the bullets: it opens with a noun phrase of the
// candidate's function ("Desenvolvedor back-end em Go e Node.js, com ..."),
// and a sentence that needs a verb uses the first person singular in
// Portuguese, as facts are written ("Consolidei 110 bots em 9"), or the
// resume style without "I" in English ("Merged 40 cron jobs"). A verb in the
// third person ("Consolidou", "Atua") reads as someone else describing the
// candidate next to bullets in the first person: thirdPerson finds it, and
// the validator and the lint refuse it.

// ptPastVerbs maps Portuguese first-person preterite forms that are never
// another word to the third person. Forms ending in "-ei" follow a rule
// (ptPreterite) and are not listed.
var ptPastVerbs = map[string]string{
	"abri": "abriu", "aprendi": "aprendeu", "assumi": "assumiu", "atendi": "atendeu",
	"atingi": "atingiu", "cobri": "cobriu", "conduzi": "conduziu", "consegui": "conseguiu",
	"construí": "construiu", "contribuí": "contribuiu", "converti": "converteu", "corrigi": "corrigiu",
	"dei": "deu", "defini": "definiu", "descobri": "descobriu", "desenvolvi": "desenvolveu",
	"distribuí": "distribuiu", "dividi": "dividiu", "escrevi": "escreveu", "estendi": "estendeu",
	"estive": "esteve", "expandi": "expandiu", "fiz": "fez", "fui": "foi", "garanti": "garantiu",
	"incluí": "incluiu", "inseri": "inseriu", "introduzi": "introduziu", "investi": "investiu",
	"mantive": "manteve", "obtive": "obteve", "produzi": "produziu", "propus": "propôs",
	"reconstruí": "reconstruiu", "reduzi": "reduziu", "reescrevi": "reescreveu", "refiz": "refez",
	"resolvi": "resolveu", "reverti": "reverteu", "segui": "seguiu", "subi": "subiu",
	"substituí": "substituiu", "tive": "teve", "transferi": "transferiu", "vendi": "vendeu",
	"concluí": "concluiu",
}

// ptPresentVerbs maps Portuguese first-person present forms that are no noun
// to the third person.
var ptPresentVerbs = map[string]string{
	"administro": "administra", "ajudo": "ajuda", "atualizo": "atualiza", "atuo": "atua",
	"automatizo": "automatiza", "colaboro": "colabora", "configuro": "configura",
	"construo": "constrói", "contribuo": "contribui", "coordeno": "coordena", "crio": "cria",
	"cuido": "cuida", "defino": "define", "desenvolvo": "desenvolve", "entrego": "entrega",
	"escrevo": "escreve", "estou": "está", "faço": "faz", "garanto": "garante",
	"gerencio": "gerencia", "integro": "integra", "lidero": "lidera", "mantenho": "mantém",
	"migro": "migra", "monitoro": "monitora", "opero": "opera", "oriento": "orienta",
	"otimizo": "otimiza", "participo": "participa", "reduzo": "reduz", "resolvo": "resolve",
	"respondo": "responde", "sou": "é", "utilizo": "utiliza", "conduzo": "conduz",
	"investigo": "investiga", "possuo": "possui", "tenho": "tem", "domino": "domina",
	"acumulo": "acumula", "busco": "busca", "trago": "traz", "levanto": "levanta",
	"distribuo": "distribui",
	// Present forms that are also nouns ("o uso", "o trabalho").
	"uso": "usa", "trabalho": "trabalha", "implemento": "implementa", "projeto": "projeta",
	"desenho": "desenha", "documento": "documenta", "apoio": "apoia", "modelo": "modela",
	"conto": "conta", "somo": "soma",
}

// ptNounLike are third-person present forms that are also common nouns or
// adjectives mid-sentence ("integração e entrega contínua"): they count as a
// verb only when they open a sentence.
var ptNounLike = map[string]bool{
	"ajuda": true, "entrega": true, "cria": true, "cuida": true, "garante": true, "opera": true,
	"usa": true, "apoia": true, "modela": true, "projeta": true, "desenha": true,
	"documenta": true, "conta": true, "soma": true, "busca": true, "integra": true,
	"é": true, "está": true, "tem": true, "faz": true, "reduz": true, "traz": true,
	"migra": true, "define": true,
}

// enThirdPerson are English verbs in the -s form a summary opens with when
// it describes the candidate in the third person ("Builds payment APIs").
var enThirdPerson = map[string]bool{
	"works": true, "builds": true, "develops": true, "leads": true, "designs": true,
	"maintains": true, "manages": true, "delivers": true, "creates": true, "integrates": true,
	"operates": true, "monitors": true, "has": true, "brings": true, "combines": true,
	"specializes": true, "investigates": true, "writes": true, "ships": true, "owns": true,
	"is": true, "automates": true, "supports": true,
}

// enOpeningVerbs are English verbs a sentence may open with that are no
// noun phrase of a function (past or base form).
var enOpeningVerbs = map[string]bool{
	"built": true, "build": true, "merged": true, "developed": true, "develop": true,
	"designed": true, "led": true, "worked": true, "work": true, "created": true,
	"implemented": true, "automated": true, "delivered": true, "maintain": true,
	"maintained": true, "investigate": true, "investigated": true, "integrated": true,
}

// ptPronouns are first-person words no sentence of the resume uses.
var ptPronouns = map[string]bool{
	"eu": true, "me": true, "mim": true, "comigo": true, "meu": true, "minha": true,
	"meus": true, "minhas": true, "nós": true, "nosso": true, "nossa": true,
	"nossos": true, "nossas": true, "conosco": true,
}

// enPronouns are first-person words of an English sentence.
var enPronouns = map[string]bool{
	"i": true, "i'm": true, "i've": true, "i'd": true, "i'll": true, "me": true,
	"my": true, "mine": true, "myself": true,
}

var (
	ptWordRe     = regexp.MustCompile(`\p{L}+`)
	sentenceSpRe = regexp.MustCompile(`[.;!?]\s+`)
	ptThirdPast  = map[string]bool{}
	ptThirdPres  = map[string]bool{}
	ptFirstForms = map[string]bool{}
)

func init() {
	for k, v := range ptPastVerbs {
		ptThirdPast[v] = true
		ptFirstForms[k] = true
	}
	for k, v := range ptPresentVerbs {
		ptThirdPres[v] = true
		ptFirstForms[k] = true
	}
}

// ptPreterite reports whether a lower-case word looks like a first-person
// preterite ending in "-ei" ("consolidei", "publiquei"); shorter words
// ("lei", "rei") do not.
func ptPreterite(w string) bool {
	return utf8.RuneCountInString(w) >= 5 && strings.HasSuffix(w, "ei")
}

// ptThirdPreterite reports whether a lower-case word looks like a
// third-person preterite ending in "-ou" ("consolidou", "atuou"), "estou"
// (first person) aside.
func ptThirdPreterite(w string) bool {
	return utf8.RuneCountInString(w) >= 5 && strings.HasSuffix(w, "ou") && w != "estou"
}

// clauses splits a text into sentences (and ";" clauses).
func clauses(text string) []string {
	var out []string
	for _, s := range sentenceSpRe.Split(strings.TrimSpace(text), -1) {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	return out
}

// thirdPerson returns the first verb of a text in the third person singular
// that describes the candidate ("Consolidou", "Atua", "e mantém",
// "Builds"), or "". A verb right after "que" belongs to a relative clause
// about something else ("serviço que detecta anomalias") and does not count;
// a capitalized word inside a sentence is a name.
func thirdPerson(text string) string {
	for _, c := range clauses(text) {
		words := ptWordRe.FindAllString(c, -1)
		for i, w := range words {
			low := strings.ToLower(w)
			opening := i == 0
			if !opening && low != w {
				continue // a name ("Huawei", "Moscou")
			}
			if i > 0 && strings.ToLower(words[i-1]) == "que" {
				continue
			}
			if opening && enThirdPerson[low] {
				return w
			}
			if ptThirdPast[low] || ptThirdPreterite(low) {
				return w
			}
			if ptThirdPres[low] && (opening || (!ptNounLike[low] && strings.ToLower(words[i-1]) == "e")) {
				return w
			}
		}
	}
	return ""
}

// opensWithVerb reports whether a text opens with a verb, in any person,
// instead of a noun phrase.
func opensWithVerb(text string) bool {
	w := ptWordRe.FindString(text)
	if w == "" {
		return false
	}
	low := strings.ToLower(w)
	if strings.HasPrefix(strings.TrimSpace(text), w+"-") {
		return false // "Back-end developer"
	}
	return thirdPerson(w) != "" || ptFirstForms[low] || ptPreterite(low) || enOpeningVerbs[low] || enThirdPerson[low]
}

// pronoun returns the first first-person pronoun of a text ("meu", "I"),
// or "".
func pronoun(text string) string {
	for _, w := range ptWordRe.FindAllString(text, -1) {
		if ptPronouns[strings.ToLower(w)] {
			return w
		}
	}
	for _, f := range strings.Fields(text) {
		if w := strings.Trim(f, `.,;:!?()"`); enPronouns[strings.ToLower(w)] {
			return w
		}
	}
	return ""
}

// summaryVoice is the reason a summary sentence breaks the summary's voice,
// or "".
func summaryVoice(text string) string {
	if v := thirdPerson(text); v != "" {
		return "verb in the third person (" + v + "); the summary opens with the function and any verb is in the first person, as the bullets"
	}
	if w := pronoun(text); w != "" {
		return "first-person pronoun (" + w + "); the summary uses none"
	}
	return ""
}

// withoutI drops a leading English "I" from a fact text ("I merged" ->
// "Merged"), the one first-person word a summary sentence can lose; ok is
// false when a pronoun remains ("my team", "minha equipe").
func withoutI(text string) (string, bool) {
	fields := strings.Fields(text)
	if len(fields) > 1 && fields[0] == "I" {
		fields = fields[1:]
		r, n := utf8.DecodeRuneInString(fields[0])
		fields[0] = string(unicode.ToUpper(r)) + fields[0][n:]
	}
	out := strings.Join(fields, " ")
	return out, pronoun(out) == ""
}
