package match

import (
	"regexp"
	"strconv"
	"strings"

	"github.com/victorcamposr/jobpilot/internal/source"
)

// maxOpenYears is the most experience, in years, a senior job may ask for and
// still count as LevelSeniorOpen.
const maxOpenYears = 2

// minOpenText is the shortest description, in bytes, read as complete. Some
// boards cut it, and a cut description does not show the years asked for.
const minOpenText = 500

var (
	// yearsRe finds a number of years: "5+ anos", "3 a 5 anos", "at least 8
	// years", "cinco anos". A range counts by its lower end.
	yearsRe = regexp.MustCompile(`(?i)(?:^|[^\p{L}\p{N}.,])(\d{1,2}|` + strings.Join(numberWords, "|") + `)` +
		`\s*(?:\(\s*\d{1,2}\s*\)\s*)?(?:\+|ou mais|or more|o m[áa]s)?` +
		`\s*(?:(?:a|à|ao?s?|to|e|[-–])\s*\d{1,2}\s*)?\+?\s*(?:ou mais\s*|or more\s*|full\s*)?(?:anos|years?|yrs|años)`)

	// yearsOfRe tells years of experience from the age of a child in a
	// benefit or the length of a contract.
	yearsOfRe = regexp.MustCompile(`(?i)experi|viv[êe]ncia|\batua(r|[çc][ãa]o|ndo)|carreira|\bcareer|hands[- ]on|professional|profissional|` +
		`\b(building|developing|working|writing|operating|shipping|desenvolvendo|trabalhando)\b|\bin (software|backend|back-end|sre|devops|engineering|development)\b`)

	// companyYearsRe is the sentence of a company about its own age.
	companyYearsRe = regexp.MustCompile(`(?i)\b(h[áa]|for|over the (last|past)|nos [úu]ltimos|in the (last|past)) (mais de |quase |over |more than |almost |nearly )?$|` +
		`\b(somos|nossa|nossos|nosso|our|we (are|have|bring)|empresa|company|fundada|founded|mercado|h[áa]) [^.;\n]{0,60}$`)

	numberWords  = []string{"tr[êe]s", "quatro", "cinco", "seis", "sete", "oito", "dez", "three", "four", "five", "six", "seven", "eight", "ten"}
	numberValues = []int{3, 4, 5, 6, 7, 8, 10, 3, 4, 5, 6, 7, 8, 10}

	// hybridRe finds a sentence that asks for days at the office. "Hybrid
	// cloud" does not match, and a sentence that also offers remote passes.
	hybridRe = regexp.MustCompile(`(?i)\b(modelo|regime|formato|modalidade|trabalho|atua[çc][ãa]o|jornada|local|vaga)\b[^.;\n]{0,30}(h[íi]brid[oa]|presencial)|` +
		`\bh[íi]brid[oa]\s*[(:,–-]?\s*\d|\bhybrid[- ](model|role|position|schedule|setup)\b|` +
		`\b\d\s*(x|vezes|dias?|days?)\b[^.;\n]{0,25}(presencia|no escrit[óo]rio|in[- ](the )?office|on[- ]?site)`)
	remoteRe = regexp.MustCompile(`(?i)\bremot`)
)

// yearsAsked returns the most years of experience a description requires
// outside its nice-to-haves, and the sentence that asks for them; 0 when it
// states none.
func yearsAsked(desc string) (int, string) {
	most, ev := 0, ""
	for _, p := range splitSections(desc) {
		if p.section == SectionNice {
			continue
		}
		for _, line := range strings.Split(p.text, "\n") {
			for _, sent := range sentences(line) {
				if !yearsOfRe.MatchString(sent) {
					continue
				}
				for _, loc := range yearsRe.FindAllStringSubmatchIndex(sent, -1) {
					n := parseYears(sent[loc[2]:loc[3]])
					// A figure above 15 is the age of the company.
					if n > most && n <= 15 && !companyYearsRe.MatchString(sent[:loc[2]]) {
						most, ev = n, snippet(sent, loc[2])
					}
				}
			}
		}
	}
	return most, ev
}

func parseYears(s string) int {
	if n, err := strconv.Atoi(s); err == nil {
		return n
	}
	for i, w := range numberWords {
		if regexp.MustCompile(`(?i)^` + w + `$`).MatchString(s) {
			return numberValues[i]
		}
	}
	return 0
}

// seniorOpen reports whether a job that is senior by title or tag asks for no
// more than maxOpenYears years of experience and no days at the office. The
// string says why it does not.
func seniorOpen(j source.Job) (bool, string) {
	if n, _ := yearsAsked(j.Description); n > maxOpenYears {
		return false, "asks for " + strconv.Itoa(n) + "+ years"
	}
	if asksHybrid(j.Description) {
		return false, "hybrid"
	}
	desc := strings.TrimSpace(j.Description)
	if len(desc) < minOpenText || strings.HasSuffix(desc, "...") || strings.HasSuffix(desc, "…") {
		return false, "description too short to tell the years"
	}
	return true, ""
}

func asksHybrid(desc string) bool {
	for _, line := range strings.Split(desc, "\n") {
		for _, sent := range sentences(line) {
			if hybridRe.MatchString(sent) && !remoteRe.MatchString(sent) {
				return true
			}
		}
	}
	return false
}
