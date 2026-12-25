package match

import (
	"math"
	"regexp"
	"strings"

	"github.com/victorcamposr/jobpilot/internal/source"
)

// How strongly a job asks for a language, from where its posting names it.
type demand int

const (
	demandNone  demand = iota
	demandNice         // only as a nice-to-have
	demandAside        // outside the requirements, in a sentence that is not about the work
	demandWork         // in the requirements, in a task or as a tag
	demandTitle        // in the title
)

// asks reports whether the demand is enough for a job to be about the
// language.
func (d demand) asks() bool { return d >= demandWork }

// workRe is a sentence about what the job builds or with what, for a
// language named outside the requirements.
var workRe = regexp.MustCompile(`(?i)desenvolv|constru|mante(r|n)|evolu|implement|program|codific|cria(r|[çc][ãa]o)|integra|atua(r|ndo|[çc][ãa]o)|utiliza|` +
	`tecnologias|linguage|\bstack\b|back-?end|\bapis?\b|build|develop|maintain|writ(e|ing|ten)|\bcod(e|ing)\b|languages?\b|technolog|desarroll|lenguaje|microsservi|microservi|servi[çc]os`)

// demandFor returns how strongly a job asks for the language in finds, and
// the text that shows it. A description with no requirements heading counts
// as requirements whole, except its nice-to-haves.
func demandFor(j source.Job, tag string, in func(string) (bool, string)) (demand, string) {
	if ok, ev := in(j.Title); ok {
		return demandTitle, "title: " + ev
	}
	for _, t := range j.Tags {
		if strings.EqualFold(strings.TrimSpace(t), tag) {
			return demandWork, "tag: " + t
		}
		if ok, _ := in(t); ok {
			return demandWork, "tag: " + t
		}
	}
	parts := splitSections(j.Description)
	hasRequired := false
	for _, p := range parts {
		hasRequired = hasRequired || p.section == SectionRequired
	}
	best, bestEv := demandNone, ""
	for _, p := range parts {
		for _, line := range strings.Split(p.text, "\n") {
			ok, ev := in(line)
			if !ok {
				continue
			}
			d := demandWork
			switch {
			case p.section == SectionNice:
				d = demandNice
			case p.section == SectionOther && hasRequired && !workRe.MatchString(ev):
				d = demandAside
			}
			if d > best {
				best, bestEv = d, ev
			}
		}
	}
	return best, bestEv
}

var (
	// offTargetRe finds a title of another trade, where Go or Node.js is a
	// tool on the side: enterprise suites, blockchain, embedded, support. Edit
	// it if one of them is yours.
	offTargetRe = regexp.MustCompile(`(?i)\b(sap|abap|advpl|protheus|totvs|servicenow|magento|vtex|wordpress|shopify|hubspot|watson|hyperledger|blockchain|` +
		`cobol|mainframe|firmware|embedded|embarcados|sysadmin|network engineer|` +
		`red team|blue team|soc|pentest(er)?|go[- ]to[- ]market|support|suporte)\b|\baquisi[çc][ãa]o\b`)

	// sideRoleRe finds a title of a neighboring trade: operations, security, data, QA,
	// architecture, mobile, front-end. A title that also says
	// back-end or full stack is a developer job ("Back-end - Segurança").
	sideRoleRe = regexp.MustCompile(`(?i)\b(sre|site reliability|database reliability|devops|devsecops|finops|cloud security|infra|infraestrutura|infrastructure|sales|salesforce|marketing|` +
		`security|qa|quality|sdet|testes|tester|dados|data (engineer|analyst|scientist)|cientista|arquitet[oa]|architect|arquitetura|` +
		`mobile|android|ios|flutter|react native|front[- ]?end|react(\.?js)?|angular|vue(\.?js)?)\b|seguran[çc]a|\barquitet[oa]\(`)
	backRe = regexp.MustCompile(`(?i)\bback[- ]?end\b|\bfull[- ]?stack\b`)

	// otherLanguageRe finds another main language in the title.
	otherLanguageRe = regexp.MustCompile(`(?i)\b(java|kotlin|php|laravel|python|django|ruby|rails|scala|rust|delphi|elixir|clojure|perl|c#|dot ?net)\b|\bc#|\.net\b`)
)

// Factors of the score for the target of the title. offTargetFactor keeps
// even a perfect match below the default cut of 50.
const (
	titleBoost          = 0.35 // of the way to 100
	otherLanguageFactor = 0.75
	offTargetFactor     = 0.45
)

// aim adjusts a score to what the title says the job is: up when it names
// the language, down when it names another trade or another main language.
// The note tells why.
func aim(score float64, title string, d demand) (float64, string) {
	if d == demandTitle {
		return score + titleBoost*(100-score), ""
	}
	if m := offTargetRe.FindString(title); m != "" {
		return score * offTargetFactor, "off target: \"" + m + "\" in the title"
	}
	if m := sideRoleRe.FindString(title); m != "" && !backRe.MatchString(title) {
		return score * offTargetFactor, "off target: \"" + strings.TrimSuffix(m, "(") + "\" in the title"
	}
	if m := otherLanguageRe.FindString(title); m != "" {
		return score * otherLanguageFactor, "the title asks for " + m
	}
	return score, ""
}

func roundScore(f float64) int { return int(math.Round(f)) }
