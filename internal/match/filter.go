package match

import (
	"regexp"
	"strings"

	"github.com/victorcamposr/jobpilot/internal/source"
)

var (
	internRe = regexp.MustCompile(`(?i)\b(intern|interns|internship|estagi[áa]ri[oa]s?|est[áa]gio|trainee|aprendiz|apprentice|pasant[íi]a)\b`)
	seniorRe = regexp.MustCompile(`(?i)\b(staff|principal|distinguished|lead|leader|l[íi]der|head|manager|gerente|director|diretor|diretora|coordenador|coordenadora|vp|vice[- ]president|chief|cto)\b`)
	juniorRe = regexp.MustCompile(`(?i)\b(junior|j[úu]nior|jr|entry[- ]level|new grad|graduate)\b`)
	midRe    = regexp.MustCompile(`(?i)\b(pleno|mid|mid[- ]level|middle|intermediate|senior|s[êe]nior|sr|ssr|semi[- ]?senior|especialista|specialist)\b`)
)

// levelOK accepts mid-level and senior jobs and those that do not say,
// rejecting internships, junior-only roles and staff, principal, lead and
// manager roles. It reads the title and the level tags of the source; the
// description is not used, since "you will mentor junior engineers" is not a
// junior job.
func levelOK(j source.Job) (bool, string) {
	t := j.Title
	if m := internRe.FindString(t); m != "" {
		return false, "level: " + strings.ToLower(m)
	}
	if m := seniorRe.FindString(t); m != "" {
		return false, "level: " + strings.ToLower(m)
	}
	if m := juniorRe.FindString(t); m != "" && !midRe.MatchString(t) {
		return false, "level: junior only"
	}
	// Level tags (backend-br labels, Himalayas seniority): reject when every
	// one of them is out of range.
	var in, out int
	var last string
	for _, tag := range j.Tags {
		switch {
		case internRe.MatchString(tag), juniorRe.MatchString(tag) && !midRe.MatchString(tag),
			seniorRe.MatchString(tag) && len(strings.Fields(tag)) <= 2, strings.EqualFold(tag, "executive"):
			out++
			last = tag
		case midRe.MatchString(tag) && len(strings.Fields(tag)) <= 2:
			in++
		}
	}
	if out > 0 && in == 0 {
		return false, "level: " + strings.ToLower(last)
	}
	return true, ""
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
