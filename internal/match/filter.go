package match

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/victorcamposr/jobpilot/internal/source"
)

// Level is the seniority a job asks for.
type Level string

const (
	LevelJunior      Level = "junior"
	LevelMid         Level = "mid"
	LevelSenior      Level = "senior"
	LevelUnspecified Level = "unspecified" // the title and the tags do not say

	// LevelSeniorOpen accepts a senior job whose description asks for no
	// minimum time of experience (see seniorOpen). It is only a setting: no
	// job has it as its level.
	LevelSeniorOpen Level = "senior_without_years"
)

// DefaultLevels are the levels accepted when settings.yaml has no levels:
// mid-level jobs and those that do not say.
var DefaultLevels = []Level{LevelMid, LevelUnspecified}

// ParseLevels reads the levels of settings.yaml. Empty gives DefaultLevels.
func ParseLevels(names []string) ([]Level, error) {
	if len(names) == 0 {
		return append([]Level(nil), DefaultLevels...), nil
	}
	var out []Level
	for _, n := range names {
		switch l := Level(strings.ToLower(strings.TrimSpace(n))); l {
		case LevelJunior, LevelMid, LevelSenior, LevelSeniorOpen, LevelUnspecified:
			out = append(out, l)
		default:
			return nil, fmt.Errorf("levels: %q is not one of junior, mid, senior, senior_without_years, unspecified", n)
		}
	}
	return out, nil
}

var (
	internRe = regexp.MustCompile(`(?i)\b(intern|interns|internship|estagi[áa]ri[oa]s?|est[áa]gio|trainee|aprendiz|apprentice|pasant[íi]a)\b`)
	// aboveRe are roles above senior, never accepted.
	aboveRe = regexp.MustCompile(`(?i)\b(staff|principal|distinguished|lead|leader|l[íi]der|head|manager|gerente|director|diretor|diretora|coordenador|coordenadora|vp|vice[- ]president|chief|cto|executive)\b`)

	// Level markers, English and Portuguese. Roman numerals and "PL"
	// (pleno) only count in upper case and in the title ("Software
	// Engineer II", "Desenvolvedor Go PL").
	levelRes = []struct {
		level Level
		re    *regexp.Regexp
	}{
		{LevelJunior, regexp.MustCompile(`(?i)\b(junior|j[úu]nior|jr|entry[- ]level|new grad|graduate)\b`)},
		{LevelMid, regexp.MustCompile(`(?i)\b(pleno|mid|mid[- ]level|middle|intermediate|intermedi[áa]rio|ssr|semi[- ]?senior)\b`)},
		{LevelSenior, regexp.MustCompile(`(?i)\b(senior|s[êe]nior|sr|especialista|specialist)\b`)},
	}
	romanRes = []struct {
		level Level
		re    *regexp.Regexp
	}{
		{LevelJunior, regexp.MustCompile(`\bI\b`)},
		{LevelMid, regexp.MustCompile(`\b(II|PL)\b`)},
		{LevelSenior, regexp.MustCompile(`\b(III|IV)\b`)},
	}
)

// plSQL is a language, not the pleno marker "PL".
var plSQL = regexp.MustCompile(`(?i)\bpl/sql\b`)

// levelsIn returns the levels a text names, in junior, mid, senior order.
// "Semi-senior" names mid (and senior), "Junior/Pleno" junior and mid.
func levelsIn(text string, roman bool) []Level {
	var out []Level
	for i, lr := range levelRes {
		hit := lr.re.MatchString(text)
		if roman && !hit {
			hit = romanRes[i].re.MatchString(plSQL.ReplaceAllString(text, ""))
		}
		if hit {
			out = append(out, lr.level)
		}
	}
	return out
}

// JobLevels returns the levels a job asks for: the ones its title names,
// else the ones its level tags name (backend-br labels, Himalayas
// seniority), else unspecified. The description is not read, since "you
// will mentor junior engineers" is not a junior job.
func JobLevels(j source.Job) []Level {
	if l := levelsIn(j.Title, true); len(l) > 0 {
		return l
	}
	seen := map[Level]bool{}
	var out []Level
	for _, tag := range j.Tags {
		if len(strings.Fields(tag)) > 2 {
			continue
		}
		for _, l := range levelsIn(tag, false) {
			if !seen[l] {
				seen[l] = true
				out = append(out, l)
			}
		}
	}
	if len(out) == 0 {
		return []Level{LevelUnspecified}
	}
	return out
}

// juniorFieldRe finds a description that states the level as a field
// ("Senioridade: Júnior").
var juniorFieldRe = regexp.MustCompile(`(?i)\b(senioridade|n[íi]vel( da vaga)?|seniority|level)\s*:\s*(j[úu]nior|jr)\b`)

// IsJunior reports whether a job is open to juniors: its title or tags name
// the level ("Júnior/Pleno" counts), or neither names one and the description
// states it as a field.
func IsJunior(j source.Job) bool {
	levels := JobLevels(j)
	if len(levels) == 1 && levels[0] == LevelUnspecified {
		return juniorFieldRe.MatchString(j.Description)
	}
	return slices.Contains(levels, LevelJunior)
}

// reservedRe finds a title that reserves the opening for people with
// disabilities ("Vaga exclusiva PcD", "Afirmativa para Pessoas com
// Deficiência"). The applicant is not in that group, so these jobs fail.
var reservedRe = regexp.MustCompile(`(?i)\bpcds?\b|pessoas? com defici|\bdeficientes?\b|people with disabilit|persons? with disabilit|personas? con discapacidad`)

// gigRe finds a title that is a paid task or an AI-training gig ("Coding
// Expert, AI Trainer", "Cybersecurity Expert | $25/hr Remote"), not a
// developer job.
var gigRe = regexp.MustCompile(`(?i)\bai trainer\b|\btrainer\b.*\b(ai|llm)\b|\$\s?\d+\s?/\s?(hr|hour)\b|\bper hour\b|\b(annotator|data label(l)?ing|rater)\b|^\S+ expert\b|\bexpert \|`)

// levelOK accepts a job when one of its levels is in allowed. Internships
// and staff, principal, lead and manager roles are always rejected, by title
// or when every level tag says so.
func levelOK(j source.Job, allowed []Level) (bool, string) {
	t := j.Title
	if m := internRe.FindString(t); m != "" {
		return false, "level: " + strings.ToLower(m)
	}
	if m := aboveRe.FindString(t); m != "" {
		return false, "level: " + strings.ToLower(m)
	}
	levels := JobLevels(j)
	if len(levels) == 1 && levels[0] == LevelUnspecified {
		for _, tag := range j.Tags {
			if len(strings.Fields(tag)) > 2 {
				continue
			}
			if m := internRe.FindString(tag); m != "" {
				return false, "level: " + strings.ToLower(m)
			}
			if m := aboveRe.FindString(tag); m != "" {
				return false, "level: " + strings.ToLower(m)
			}
		}
	}
	var names []string
	for _, l := range levels {
		for _, a := range allowed {
			if l == a {
				return true, ""
			}
		}
		names = append(names, string(l))
	}
	reason := "level: " + strings.Join(names, "/")
	if slices.Contains(levels, LevelSenior) && slices.Contains(allowed, LevelSeniorOpen) {
		ok, why := seniorOpen(j)
		if ok {
			return true, ""
		}
		reason += ", " + why
	}
	return false, reason
}

// Region classes of a location hint.
type region int

const (
	regionNeutral region = iota // "Remote", empty: says nothing
	regionBrazil
	regionLatAm
	regionAnywhere
	regionForeign
)

var (
	brazilRe = regexp.MustCompile(`(?i)\b(brazil|brasil|br|s[ãa]o paulo|rio de janeiro|belo horizonte|curitiba|porto alegre|florian[óo]polis|recife|campinas|bras[íi]lia|salvador|fortaleza|goi[âa]nia|manaus|bel[ée]m|vit[óo]ria)\b`)
	// A Latin America-wide hint: the job takes candidates from the whole region.
	latamRe = regexp.MustCompile(`(?i)\b(latam|lat ?am|latin america|am[ée]rica latina|south america|am[ée]rica do sul|sudam[ée]rica|americas|the americas)\b`)
	// One Latin American country or city other than Brazil: the job takes
	// residents of that country only, so it counts as foreign.
	latamPlaceRe = regexp.MustCompile(`(?i)\b(argentina|mexico|m[ée]xico|colombia|col[ôo]mbia|chile|peru|per[úu]|uruguay|uruguai|paraguay|paraguai|bolivia|bol[íi]via|ecuador|equador|costa rica|panama|panam[áa]|guatemala|buenos aires|mexico city|cdmx|bogot[áa]|medell[íi]n|santiago|montevideo|lima|quito)\b`)
	anyRe        = regexp.MustCompile(`(?i)\b(anywhere|worldwide|global|globally|world ?wide|any ?where in the world|todo o mundo|qualquer lugar)\b`)
	neutRe       = regexp.MustCompile(`(?i)^\s*(remote|remoto|remota|fully remote|100% ?remot[oe]|home[- ]office|hybrid|h[íi]brido|on[- ]?site|presencial|\+ ?\d+ cidades|\+ ?\d+ (more|locations)|multiple locations|v[áa]rias cidades)?\s*$`)

	// Phrases that limit a job with no location hint to a foreign country.
	restrictedRe = regexp.MustCompile(`(?i)(\b(us|u\.s\.|usa|united states|uk|eu|europe|european union|canada|north america)[- ](only|based)\b|\bonly (open to|accepting) (candidates|applicants) (in|from|based in) (the )?(us|u\.s\.|usa|united states|uk|europe|eu|canada)\b|\bmust (be|reside|live) (located |based )?in (the )?(us|u\.s\.|usa|united states|uk|united kingdom|europe|eu|canada)\b|\b(authorized|eligible|authorised) to work in the (us|u\.s\.|united states|uk|united kingdom|eu)\b|\bwithin the (us|u\.s\.|united states|eu|european union)\b|\bus citizens?\b|\bsecurity clearance\b)`)
	friendlyRe   = regexp.MustCompile(`(?i)\b(brazil|brasil|latam|latin america|am[ée]rica latina|south america|work from anywhere|anywhere in the world|worldwide)\b`)
)

func classify(hint string) region {
	h := strings.TrimSpace(hint)
	switch {
	case neutRe.MatchString(h):
		return regionNeutral
	case brazilRe.MatchString(h):
		return regionBrazil
	case anyRe.MatchString(h):
		return regionAnywhere
	case latamRe.MatchString(h):
		return regionLatAm
	}
	return regionForeign
}

// regionOK keeps jobs a candidate in Brazil can take. International
// candidates skip the check. A Latin America-wide job passes; a job for one
// other Latin American country (title or location) does not, since those hire
// residents only. A job with no location at all passes with a note unless its
// description limits it to the US, the UK or Europe.
func regionOK(j source.Job, international bool) (ok bool, reason, note string) {
	if international {
		return true, "", ""
	}
	if friendlyRe.MatchString(j.Title) {
		return true, "", ""
	}
	var foreign []string
	for _, h := range j.Countries {
		switch classify(h) {
		case regionBrazil, regionLatAm, regionAnywhere:
			return true, "", ""
		case regionForeign:
			foreign = append(foreign, h)
		}
	}
	if len(foreign) > 0 {
		return false, "region: " + strings.Join(foreign, ", "), ""
	}
	if m := latamPlaceRe.FindString(j.Title); m != "" {
		return false, "region: \"" + m + "\" in the title", ""
	}
	if j.LocalCompany {
		return true, "", ""
	}
	if m := restrictedRe.FindString(j.Description); m != "" {
		return false, "region: \"" + m + "\"", ""
	}
	if friendlyRe.MatchString(j.Description) {
		return true, "", ""
	}
	return true, "", "region not stated"
}

// Language is a programming language the filter accepts a job for.
type Language string

const (
	LanguageGo   Language = "go"
	LanguageNode Language = "node" // Node.js, NestJS
)

// DefaultLanguages are the languages accepted when settings.yaml has none.
var DefaultLanguages = []Language{LanguageGo}

// ParseLanguages reads the languages of settings.yaml. Empty gives
// DefaultLanguages.
func ParseLanguages(names []string) ([]Language, error) {
	if len(names) == 0 {
		return append([]Language(nil), DefaultLanguages...), nil
	}
	var out []Language
	for _, n := range names {
		switch l := Language(strings.ToLower(strings.TrimSpace(n))); l {
		case LanguageGo, LanguageNode:
			if !slices.Contains(out, l) {
				out = append(out, l)
			}
		default:
			return nil, fmt.Errorf("languages: %q is not one of go, node", n)
		}
	}
	return out, nil
}

// Label is the name of the language in a reason ("no Go or Node.js").
func (l Language) Label() string {
	if l == LanguageNode {
		return "Node.js"
	}
	return "Go"
}

// noLanguageReason is the reason of a job that asks for none of langs.
func noLanguageReason(langs []Language) string {
	names := make([]string, len(langs))
	for i, l := range langs {
		names[i] = l.Label()
	}
	return "no " + strings.Join(names, " or ")
}

// English is how much English the candidate can work in.
type English string

const (
	EnglishAny   English = "any"   // no filter
	EnglishBasic English = "basic" // jobs asking for spoken English fail, and foreign companies' jobs in English
)

// ParseEnglish reads the english key of settings.yaml. Empty gives
// EnglishAny.
func ParseEnglish(s string) (English, error) {
	switch e := English(strings.ToLower(strings.TrimSpace(s))); e {
	case "":
		return EnglishAny, nil
	case EnglishAny, EnglishBasic:
		return e, nil
	}
	return "", fmt.Errorf("english: %q is not one of any, basic", s)
}

var (
	// englishAskRe finds a requirement of spoken, fluent or advanced English,
	// in Portuguese, Spanish and English: "inglês avançado", "inglês
	// intermediário/avançado", "fluência em inglês", "inglês (B2)", "advanced
	// English", "fluent in English", "English (C1)". "Inglês técnico" and a
	// bare "inglês" do not match. Go's \b is ASCII-only, so no \b follows an
	// accented letter.
	englishAskRe = regexp.MustCompile(`(?i)` +
		// PT/ES: inglês + level.
		`ingl[êée]s\s*[(:,\-–]?\s*(?:n[íi]vel\s*)?(?:avan[çcz]ado|fluente|fluido|intermedi[áa]rio|intermedio|conversacional|proficiente|obrigat[óo]rio|(?:b2|c1|c2)\b)` +
		// PT/ES: fluência em inglês, comunicação em inglês, reuniões em inglês.
		`|(?:flu[êe]ncia|fluidez|profici[êe]ncia|conversa[çc][ãa]o|comunica[çc][ãa]o(?:\s+(?:oral|verbal|escrita|fluente))?|reuni[õo]es|entrevistas?)\s+(?:em|no|de|en)\s+ingl[êée]s` +
		`|\bfal(?:ar|e|a)\s+ingl[êe]s|\b(?:bom|boa|[óo]timo|s[óo]lido)\s+(?:n[íi]vel\s+de\s+)?ingl[êe]s` +
		`|\bnivel\s+(?:de\s+)?ingl[ée]s\s+(?:avanzado|alto|fluido)` +
		// EN: advanced English, strong written and verbal English.
		`|\b(?:advanced|fluent|fluency|proficient|business|professional|conversational|excellent|strong|good|(?:upper[- ])?intermediate)\s+(?:(?:level|command)\s+(?:of\s+)?)?(?:(?:written\s+and\s+(?:spoken|verbal)|(?:spoken|verbal)\s+and\s+written|spoken|verbal|written)\s+)?english\b` +
		// EN: English (C1), English fluency, English is required.
		`|\benglish(?:\s+language)?\s*(?:at\s+(?:a\s+)?)?[(:,\-–]?\s*(?:level\s*[(:,\-–]?\s*)?(?:fluency|proficiency|fluent|advanced|(?:upper[- ])?intermediate|(?:b2|c1|c2)\b)` +
		// EN: B2+ English, an English-speaking team, interviews in English.
		`|\b(?:b2|c1|c2)\+?\s+(?:level\s+(?:of\s+)?)?english\b|\benglish[- ]speaking\b` +
		`|\b(?:interviews?|meetings|calls)\s+(?:\w+\s+){0,3}in\s+english\b` +
		`|\benglish\s+(?:is\s+)?(?:required|mandatory|a must)\b` +
		// EN: fluent in English, communication skills in English.
		`|\b(?:fluency|proficiency|proficient|fluent|communicate|communication(?:\s+skills)?)\s+in\s+(?:the\s+|written\s+|spoken\s+)?english\b`)

	// englishReadingRe, right after a match, makes it a reading requirement
	// ("inglês intermediário para leitura de documentação"), which passes.
	englishReadingRe = regexp.MustCompile(`(?i)^.{0,40}?(t[ée]cnico|leitura|lectura|reading|documenta)`)
	// englishWritingRe undoes it: "fluent in English for written documentation".
	englishWritingRe = regexp.MustCompile(`(?i)^.{0,40}?(written|writing|escrit[ao]|escrever|escribir)`)

	// englishOptionalRe makes a sentence that asks for English a nice-to-have
	// ("inglês avançado é um diferencial"), which passes.
	englishOptionalRe = regexp.MustCompile(`(?i)diferencia|desej[áa]ve|deseable|\bplus\b|nice[- ]to[- ]have|\bbonus\b|\bb[ôo]nus\b|n[ãa]o (é )?obrigat[óo]rio|not required|\boptional\b|opcional|\bpreferred\b|preferencial|valorizad[oa]`)
)

// Common function words of English and of Portuguese or Spanish, to tell the
// language a description is written in. Words both sides use ("a", "as",
// "do", "no") are left out.
var (
	englishStopwords = set("the", "and", "of", "to", "you", "with", "for", "our", "we", "will", "are", "is", "in",
		"on", "be", "your", "this", "that", "have", "an", "at", "or", "from", "by", "who", "what", "it", "their",
		"they", "can", "about", "us", "all", "which")
	romanceStopwords = set("de", "e", "o", "que", "para", "com", "em", "os", "da", "das", "dos", "uma", "um",
		"você", "voce", "não", "nao", "na", "nas", "nos", "se", "por", "mais", "ao", "aos", "seu", "sua", "seus",
		"suas", "é", "nossa", "nosso", "nossos", "ou", "pelo", "pela", "como", "el", "la", "los", "las", "y",
		"en", "con", "del", "una", "es", "tu", "nuestro", "nuestra", "lo", "al", "más", "usted")
)

// writtenInEnglish reports whether a description is written in English: at
// least 20 function words counted, 70% or more of them English. The title
// is not read; many Brazilian jobs have an English title over a Portuguese
// description, and a bilingual description passes.
func writtenInEnglish(desc string) bool {
	var en, ro int
	for _, w := range strings.FieldsFunc(strings.ToLower(desc), func(r rune) bool { return !unicode.IsLetter(r) }) {
		switch {
		case englishStopwords[w]:
			en++
		case romanceStopwords[w]:
			ro++
		}
	}
	return en+ro >= 20 && float64(en) >= 0.7*float64(en+ro)
}

// AsksEnglish reports whether a job needs more English than reading: its
// description is written in English by a foreign company, or it asks for
// fluent, advanced or spoken English outside a nice-to-have. A Brazilian or
// Latin American company (LocalCompany) often posts in English and
// interviews in the local language, so there the text alone does not fail.
// The string shows why.
func AsksEnglish(j source.Job) (bool, string) {
	if !j.LocalCompany && writtenInEnglish(j.Description) {
		return true, "description in English"
	}
	if ev := englishAsk(j.Title); ev != "" {
		return true, "title: " + ev
	}
	for _, p := range splitSections(j.Description) {
		if p.section == SectionNice {
			continue
		}
		if ev := englishAsk(p.text); ev != "" {
			return true, ev
		}
	}
	return false, ""
}

// englishAsk returns the sentence of text that requires English, shortened,
// or "".
func englishAsk(text string) string {
	for _, line := range strings.Split(text, "\n") {
		for _, sent := range sentences(line) {
			if englishOptionalRe.MatchString(sent) {
				continue
			}
			for _, loc := range englishAskRe.FindAllStringIndex(sent, -1) {
				if rest := sent[loc[1]:]; !englishReadingRe.MatchString(rest) || englishWritingRe.MatchString(rest) {
					return snippet(sent, loc[0])
				}
			}
		}
	}
	return ""
}
