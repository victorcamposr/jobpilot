package resume

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Facts in a profile are often written in the first person ("Consolidei 110
// bots em 9", "I merged 40 cron jobs"), while the summary the model writes
// is impersonal: third person in Portuguese, the usual resume style without
// "I" in English. impersonal turns a fact text into that voice before it
// goes into the summary.

// ptVerbs maps Portuguese first-person singular verb forms that are never
// another word to the third person. Preterite forms ending in "-ei" follow a
// rule (ptPreterite) and are not listed.
var ptVerbs = map[string]string{
	// Preterite, -er and -ir verbs and irregular ones.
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
	// Present tense forms that are no noun.
	"administro": "administra", "ajudo": "ajuda", "atualizo": "atualiza", "atuo": "atua",
	"automatizo": "automatiza", "colaboro": "colabora", "configuro": "configura",
	"construo": "constrói", "contribuo": "contribui", "coordeno": "coordena", "crio": "cria",
	"cuido": "cuida", "defino": "define", "desenvolvo": "desenvolve", "entrego": "entrega",
	"escrevo": "escreve", "estou": "está", "faço": "faz", "garanto": "garante",
	"gerencio": "gerencia", "integro": "integra", "lidero": "lidera", "mantenho": "mantém",
	"migro": "migra", "monitoro": "monitora", "opero": "opera", "oriento": "orienta",
	"otimizo": "otimiza", "participo": "participa", "reduzo": "reduz", "resolvo": "resolve",
	"respondo": "responde", "sou": "é", "utilizo": "utiliza", "conduzo": "conduz",
}

// ptOpening are present tense forms that are also nouns ("o uso", "o
// trabalho"): converted only as the sentence's opening word.
var ptOpening = map[string]string{
	"uso": "usa", "trabalho": "trabalha", "implemento": "implementa", "projeto": "projeta",
	"desenho": "desenha", "documento": "documenta", "apoio": "apoia", "modelo": "modela",
}

// ptPronouns are first-person words no conversion removes.
var ptPronouns = map[string]bool{
	"eu": true, "me": true, "mim": true, "comigo": true, "meu": true, "minha": true,
	"meus": true, "minhas": true, "nós": true, "nosso": true, "nossa": true,
	"nossos": true, "nossas": true, "conosco": true,
}

// enPronouns are first-person words of an English fact.
var enPronouns = map[string]bool{
	"i": true, "i'm": true, "i've": true, "i'd": true, "i'll": true, "me": true,
	"my": true, "mine": true, "myself": true,
}

var ptWordRe = regexp.MustCompile(`\p{L}+`)

// ptPreterite turns a first-person preterite ending in "-ei" into the third
// person: "consolidei" -> "consolidou", "publiquei" -> "publicou",
// "entreguei" -> "entregou", "comecei" -> "começou". Shorter words ("lei",
// "rei") are left alone.
func ptPreterite(w string) (string, bool) {
	if utf8.RuneCountInString(w) < 5 || !strings.HasSuffix(w, "ei") {
		return "", false
	}
	stem := strings.TrimSuffix(w, "ei")
	switch {
	case strings.HasSuffix(stem, "qu"):
		return strings.TrimSuffix(stem, "qu") + "cou", true
	case strings.HasSuffix(stem, "gu"):
		return strings.TrimSuffix(stem, "u") + "ou", true
	case strings.HasSuffix(stem, "c"):
		return strings.TrimSuffix(stem, "c") + "çou", true
	}
	return stem + "ou", true
}

// matchCase writes to with the capitalization of from.
func matchCase(from, to string) string {
	r, _ := utf8.DecodeRuneInString(from)
	if !unicode.IsUpper(r) {
		return to
	}
	t, n := utf8.DecodeRuneInString(to)
	return string(unicode.ToUpper(t)) + to[n:]
}

// impersonal rewrites a fact text without the first person: Portuguese
// verbs go to the third person, a leading English "I" is dropped. Both rule
// sets run whatever the language, since a fact may be in another language
// than the rest of the profile and neither matches a word of the other
// language. ok is false when first-person words remain that no rule
// rewrites ("my team", "minha equipe"): the text must not go into the
// summary.
func impersonal(text string) (string, bool) {
	first := true
	out := ptWordRe.ReplaceAllStringFunc(strings.TrimSpace(text), func(w string) string {
		opening := first
		first = false
		low := strings.ToLower(w)
		if v, ok := ptVerbs[low]; ok {
			return matchCase(w, v)
		}
		if v, ok := ptOpening[low]; ok && opening {
			return matchCase(w, v)
		}
		if opening || low == w {
			// A capitalized word inside the sentence is a name ("Huawei").
			if v, ok := ptPreterite(low); ok {
				return matchCase(w, v)
			}
		}
		return w
	})
	fields := strings.Fields(out)
	if len(fields) > 1 && fields[0] == "I" {
		fields = fields[1:]
		fields[0] = matchCase("I", fields[0])
	}
	out = strings.Join(fields, " ")
	for _, w := range ptWordRe.FindAllString(out, -1) {
		if ptPronouns[strings.ToLower(w)] {
			return out, false
		}
	}
	for _, f := range fields {
		if enPronouns[strings.ToLower(strings.Trim(f, `.,;:!?()"`))] {
			return out, false
		}
	}
	return out, true
}

// firstPerson reports whether a sentence speaks in the first person.
func firstPerson(text string) bool {
	text = strings.Join(strings.Fields(text), " ")
	out, ok := impersonal(text)
	return !ok || out != text
}
