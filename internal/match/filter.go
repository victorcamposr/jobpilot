package match

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/victorcamposr/jobpilot/internal/source"
)

// Level is the seniority a job asks for.
type Level string

const (
	LevelJunior      Level = "junior"
	LevelMid         Level = "mid"
	LevelSenior      Level = "senior"
	LevelUnspecified Level = "unspecified" // the title and the tags do not say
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
		case LevelJunior, LevelMid, LevelSenior, LevelUnspecified:
			out = append(out, l)
		default:
			return nil, fmt.Errorf("levels: %q is not one of junior, mid, senior, unspecified", n)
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
	return false, "level: " + strings.Join(names, "/")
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
	latamRe  = regexp.MustCompile(`(?i)\b(latam|lat ?am|latin america|am[ée]rica latina|south america|am[ée]rica do sul|sudam[ée]rica|americas|the americas|argentina|mexico|m[ée]xico|mx|colombia|chile|cl|peru|per[úu]|pe|uruguay|uruguai|uy|paraguay|paraguai|py|bolivia|ecuador|equador|costa rica|panama|guatemala|buenos aires|mexico city|cdmx|bogot[áa]|medell[íi]n|santiago|montevideo|lima|quito)\b`)
	anyRe    = regexp.MustCompile(`(?i)\b(anywhere|worldwide|global|globally|world ?wide|any ?where in the world|todo o mundo|qualquer lugar)\b`)
	neutRe   = regexp.MustCompile(`(?i)^\s*(remote|remoto|remota|fully remote|100% ?remot[oe]|home[- ]office|hybrid|h[íi]brido|on[- ]?site|presencial|\+ ?\d+ cidades|\+ ?\d+ (more|locations)|multiple locations|v[áa]rias cidades)?\s*$`)

	// Phrases that limit a job with no location hint to a foreign country.
	restrictedRe = regexp.MustCompile(`(?i)(\b(us|u\.s\.|usa|united states|uk|eu|europe|european union|canada|north america)[- ](only|based)\b|\bonly (open to|accepting) (candidates|applicants) (in|from|based in) (the )?(us|u\.s\.|usa|united states|uk|europe|eu|canada)\b|\bmust (be|reside|live) (located |based )?in (the )?(us|u\.s\.|usa|united states|uk|united kingdom|europe|eu|canada)\b|\b(authorized|eligible|authorised) to work in the (us|u\.s\.|united states|uk|united kingdom|eu)\b|\bwithin the (us|u\.s\.|united states|eu|european union)\b|\bus citizens?\b|\bsecurity clearance\b)`)
	friendlyRe   = regexp.MustCompile(`(?i)\b(brazil|brasil|latam|latin america|am[ée]rica latina|south america|work from anywhere|anywhere in the world|worldwide)\b`)
)

// ISO codes of Latin American countries, as Lever sends them.
var latamCodes = set("AR", "BO", "CL", "CO", "CR", "EC", "GT", "MX", "PA", "PE", "PY", "UY", "BR")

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
// candidates skip the check. A job with no location at all passes with a note
// unless its description limits it to the US, the UK or Europe.
func regionOK(j source.Job, international bool) (ok bool, reason, note string) {
	if international {
		return true, "", ""
	}
	var foreign []string
	latamCode := false
	for _, h := range j.Countries {
		if latamCodes[strings.TrimSpace(h)] {
			// "AR" or "CO" may also be a US state ("Denver, CO"): it only
			// counts when no other hint is foreign.
			latamCode = true
			continue
		}
		switch classify(h) {
		case regionBrazil, regionLatAm, regionAnywhere:
			return true, "", ""
		case regionForeign:
			foreign = append(foreign, h)
		}
	}
	if latamCode && len(foreign) == 0 {
		return true, "", ""
	}
	if len(foreign) > 0 {
		return false, "region: " + strings.Join(foreign, ", "), ""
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
