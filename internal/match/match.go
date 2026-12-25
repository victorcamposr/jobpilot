// Package match filters jobs (remote, region, language, level, English),
// scores them
// against the profile and lists the skills they ask for that the profile
// lacks.
package match

import (
	"math"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/victorcamposr/jobpilot/internal/profile"
	"github.com/victorcamposr/jobpilot/internal/source"
)

// Section of a job description a term was found in.
const (
	SectionTitle    = "title"
	SectionTags     = "tags"
	SectionRequired = "required"
	SectionNice     = "nice"
	SectionOther    = "other"
)

// Weights of a term by section. When the description has no requirements
// heading, "other" text counts as required: there is nothing to tell them
// apart.
var sectionWeight = map[string]float64{
	SectionTitle:    1.0,
	SectionRequired: 1.0,
	SectionTags:     0.8,
	SectionOther:    0.6,
	SectionNice:     0.4,
}

// Weights of a profile skill by evidence.
var evidenceWeight = map[profile.Evidence]float64{
	profile.EvidenceWork:     1.0,
	profile.EvidenceProject:  0.7,
	profile.EvidenceStudying: 0.25,
}

// Hit is one term found in a job.
type Hit struct {
	Term     string           `json:"term"`
	Section  string           `json:"section"`
	Weight   float64          `json:"weight"`
	Evidence profile.Evidence `json:"evidence,omitempty"` // empty: not in the profile
	Credit   float64          `json:"credit"`
}

// Gap is a term the job asks for and the profile does not have.
type Gap struct {
	Term    string `json:"term"`
	Section string `json:"section"`
}

// Result is the verdict on one job.
type Result struct {
	Passed bool     `json:"passed"`
	Reason string   `json:"reason,omitempty"` // first filter that failed
	Notes  []string `json:"notes,omitempty"`
	// Language is the accepted language the job asks for (Go first).
	Language     Language `json:"language,omitempty"`
	GoEvidence   string   `json:"go_evidence,omitempty"`
	NodeEvidence string   `json:"node_evidence,omitempty"` // read only when node is accepted
	Score        int      `json:"score"`
	Hits         []Hit    `json:"hits"`
	Gaps         []Gap    `json:"gaps"`
}

// GapTerms returns the names of the gaps.
func (r Result) GapTerms() []string {
	out := make([]string, len(r.Gaps))
	for i, g := range r.Gaps {
		out[i] = g.Term
	}
	return out
}

// Matcher evaluates jobs against one profile.
type Matcher struct {
	answers   *profile.Answers
	vocab     *Vocab
	levels    []Level
	languages []Language
	english   English
	local     func(company string) bool
}

// New builds a matcher over the vocabulary of the profile (see NewVocab).
func New(p *profile.Profile, a *profile.Answers) *Matcher {
	return &Matcher{answers: a, vocab: NewVocab(p), levels: DefaultLevels, languages: DefaultLanguages, english: EnglishAny}
}

// SetLevels sets the job levels the filter accepts; empty restores
// DefaultLevels.
func (m *Matcher) SetLevels(levels []Level) {
	if len(levels) == 0 {
		levels = DefaultLevels
	}
	m.levels = append([]Level(nil), levels...)
}

// SetLanguages sets the languages the filter accepts a job for; empty
// restores DefaultLanguages.
func (m *Matcher) SetLanguages(langs []Language) {
	if len(langs) == 0 {
		langs = DefaultLanguages
	}
	m.languages = append([]Language(nil), langs...)
}

// SetEnglish sets how much English the candidate works in; with
// EnglishBasic a job that needs more fails (see AsksEnglish). Empty is
// EnglishAny.
func (m *Matcher) SetEnglish(e English) {
	if e == "" {
		e = EnglishAny
	}
	m.english = e
}

// SetLocalCompanies sets how to tell a Brazilian or Latin American company by
// its name, for jobs that do not come from its own board. Nil: only the
// boards of companies.yaml count.
func (m *Matcher) SetLocalCompanies(local func(company string) bool) { m.local = local }

// Vocab returns the terms the matcher recognizes.
func (m *Matcher) Vocab() *Vocab { return m.vocab }

// Evaluate filters and scores a job. The score is computed even when a
// filter fails, so `list --all` can still rank rejected jobs.
func (m *Matcher) Evaluate(j source.Job) Result {
	r := Result{Passed: true}
	if m.local != nil && m.local(j.Company) {
		j.LocalCompany = true
	}
	fail := func(reason string) {
		if r.Passed {
			r.Passed, r.Reason = false, reason
		}
	}
	if !j.Remote {
		fail("not remote")
	}
	ok, reason, note := regionOK(j, m.answers != nil && m.answers.International)
	if !ok {
		fail(reason)
	}
	if note != "" {
		r.Notes = append(r.Notes, note)
	}
	d := m.language(j, &r)
	switch {
	case r.Language == "" && d > demandNone:
		fail(noLanguageReason(m.languages) + " in the requirements")
	case r.Language == "":
		fail(noLanguageReason(m.languages))
	}
	if ok, reason := levelOK(j, m.levels); !ok {
		fail(reason)
	}
	if m.english == EnglishBasic {
		if asks, ev := AsksEnglish(j); asks {
			fail("asks for English")
			r.Notes = append(r.Notes, "English: "+ev)
		}
	}
	if reservedRe.MatchString(j.Title) {
		fail("reserved for people with disabilities")
	}
	if gigRe.MatchString(j.Title) {
		fail("gig or AI-training task, not a developer job")
	}
	if m.answers != nil && j.Contract != "" && !m.answers.AcceptsContract(j.Contract) {
		r.Notes = append(r.Notes, "contract "+j.Contract+" not in answers")
	}
	m.score(j, &r, d)
	return r
}

// language sets the evidence of the languages and r.Language to the accepted
// one the job asks for most, Go before Node.js, and returns how strongly. A
// language the job only mentions, or lists as a nice-to-have, is no match. Go
// is always looked for, so `show` tells why a Node.js job without Go passed.
func (m *Matcher) language(j source.Job, r *Result) demand {
	goDemand, ev := demandFor(j, "go", goIn)
	r.GoEvidence = ev
	best := demandNone
	pick := func(d demand, l Language) {
		if d > best {
			best = d
			if d.asks() {
				r.Language = l
			}
		}
	}
	if slices.Contains(m.languages, LanguageGo) {
		pick(goDemand, LanguageGo)
	}
	if slices.Contains(m.languages, LanguageNode) {
		var d demand
		d, r.NodeEvidence = demandFor(j, "node", nodeIn)
		pick(d, LanguageNode)
	}
	return best
}

func (m *Matcher) score(j source.Job, r *Result, d demand) {
	parts := []part{{SectionTitle, j.Title}, {SectionTags, strings.Join(j.Tags, "\n")}}
	parts = append(parts, splitSections(j.Description)...)
	hasRequired := false
	lower := make([]string, len(parts))
	for i, p := range parts {
		lower[i] = strings.ToLower(p.text)
		if p.section == SectionRequired {
			hasRequired = true
		}
	}

	var total, credit float64
	for _, t := range m.vocab.terms {
		best := ""
		bestW := 0.0
		for i, p := range parts {
			if p.text == "" {
				continue
			}
			w := sectionWeight[p.section]
			if p.section == SectionOther && !hasRequired {
				w = sectionWeight[SectionRequired]
			}
			if w > bestW && t.inFolded(p.text, lower[i]) {
				best, bestW = p.section, w
			}
		}
		if best == "" {
			continue
		}
		h := Hit{Term: t.Name, Section: best, Weight: bestW}
		if t.Skill != nil {
			h.Evidence = t.Skill.Evidence
			h.Credit = bestW * evidenceWeight[t.Skill.Evidence]
		} else {
			r.Gaps = append(r.Gaps, Gap{Term: t.Name, Section: best})
		}
		total += bestW
		credit += h.Credit
		r.Hits = append(r.Hits, h)
	}
	if total > 0 {
		f, note := aim(100*credit/total*damping(len(r.Hits)), j.Title, d)
		r.Score = roundScore(f)
		if note != "" {
			r.Notes = append(r.Notes, note)
		}
	}
	sort.SliceStable(r.Hits, func(a, b int) bool { return r.Hits[a].Weight > r.Hits[b].Weight })
	sort.SliceStable(r.Gaps, func(a, b int) bool {
		return sectionWeight[r.Gaps[a].Section] > sectionWeight[r.Gaps[b].Section]
	})
}

// damping shrinks the score of a job that names few technologies: one or two
// recognized terms say little about the fit, so such a job tops out at 63 or
// 70 instead of 100. Six terms or more count in full.
func damping(terms int) float64 {
	return math.Min(1, 0.55+0.075*float64(terms))
}

type part struct {
	section string
	text    string
}

var (
	niceHeadRe   = regexp.MustCompile(`(?i)(diferencia(l|is)|nice[- ]to[- ]haves?|desej[áa]ve(l|is)|\bbonus\b|\bb[ôo]nus\b|\bplus(es)?\b|preferred|good to have|pontos extras|extra points|would be (great|nice)|seria (legal|ótimo|bom)|ser[áa] um diferencial|not required)`)
	reqHeadRe    = regexp.MustCompile(`(?i)^(requisitos|requirements?|required|qualifications|qualificaç(ões|ão)|minimum qualifications|basic qualifications|what you('ll| will)? need|what we('re| are)? looking for|what you bring|what you have|o que (você precisa|esperamos|buscamos|procuramos)|o que (é|e) necess[áa]rio|must[- ]haves?|you (have|bring|should have)|who you are|about you|sobre (você|voce)|(technical |key )?skills|habilidades|compet[êe]ncias|conhecimentos|experi[êe]ncias?( necess[áa]rias?)?|(seu |your |nosso |our )?perfil|your profile|(tech )?stack|nossa stack|requisitos e qualificaç(ões|ão)|o que você precisa ter|lo que buscamos|requisitos excluyentes)\b`)
	otherHeadRe  = regexp.MustCompile(`(?i)^(benef[íi]cios|benefits|perks|about (us|the (company|team|role|job))|sobre (a|o|n[óo]s)\b|responsabilidades|responsibilities|what you('ll| will) do|o que você (vai|ir[áa]) fazer|atividades|the role|a vaga|descriç(ão|ao)|(job )?description|our (team|culture|values)|nossa cultura|why (join|us)|por que|how to apply|como se candidatar|etapas|processo seletivo|(the )?hiring process|compensation|salary|remuneraç(ão|ao)|informaç(ões|ão) adicionais|local|location)`)
	inlineNiceRe = regexp.MustCompile(`(?i)(is a (big )?plus|are a plus|nice to have|é um diferencial|será um diferencial|são diferenciais|desejável|is a bonus|bonus points|preferred but not required)`)
	// unmarkedItemRe is a list item without its bullet ("Experiência com Go"),
	// which would read as a requirements heading.
	unmarkedItemRe = regexp.MustCompile(`(?i)^(experi[êe]ncias?|experiencia|experience|conhecimentos?|habilidades?|compet[êe]ncias?|skills?)( \p{L}+)? (com|em|no|na|nos|nas|sobre|in|with|on|of)\s`)
	headTrimRe     = regexp.MustCompile(`^[\s#*•\-–:]+|[\s#*•\-–:]+$`)
)

// splitSections cuts a description into requirement, nice-to-have and other
// parts using PT, EN and ES headings. A line that says "is a plus" inline is
// nice-to-have wherever it is.
func splitSections(desc string) []part {
	desc = unglue(desc)
	cur := SectionOther
	var out []part
	var buf []string
	flush := func() {
		if len(buf) > 0 {
			out = append(out, part{cur, strings.Join(buf, "\n")})
			buf = nil
		}
	}
	for _, line := range strings.Split(desc, "\n") {
		if kind, ok := heading(line); ok {
			flush()
			cur = kind
			buf = append(buf, line) // a heading can name a skill too
			continue
		}
		if cur != SectionNice && inlineNiceRe.MatchString(line) {
			for _, sent := range sentences(line) {
				if inlineNiceRe.MatchString(sent) {
					flush()
					out = append(out, part{SectionNice, sent})
				} else {
					buf = append(buf, sent)
				}
			}
			continue
		}
		buf = append(buf, line)
	}
	flush()
	return out
}

// Boards that strip the markup glue headings to the text around them
// ("...resultados.Responsabilidades e atribuiçõesDesenvolver APIs").
// gluedHeadRe are the headings long enough not to be prose.
var (
	gluedHeadRe = regexp.MustCompile(`(Responsabilidades e atribuiç(?:ões|ão)|Requisitos e qualificaç(?:ões|ão)|Requisitos (?:obrigatórios|Obrigatórios|desejáveis|Desejáveis)|` +
		`Informações adicionais|Descrição da vaga|Principais responsabilidades|(?:(?:Serão|São|Será|Será um|É um) )?[Dd]iferencia(?:is|l)|Benefícios|Etapas do processo)(\p{Lu}|:\s*\p{Lu})`)
	gluedSentenceRe = regexp.MustCompile(`(\p{Ll}[.;!?])(\p{Lu}\p{Ll})`)
)

// unglue puts glued headings and sentences back on lines of their own.
func unglue(desc string) string {
	desc = gluedHeadRe.ReplaceAllString(desc, "\n$1\n$2")
	if !gluedSentenceRe.MatchString(desc) {
		return desc
	}
	return gluedSentenceRe.ReplaceAllString(desc, "$1\n$2")
}

// heading reports whether a line is a section heading and which kind.
func heading(line string) (string, bool) {
	line = strings.TrimSpace(line)
	if strings.HasPrefix(line, "- ") || strings.HasPrefix(line, "* ") || strings.HasPrefix(line, "•") {
		return "", false // list item
	}
	if unmarkedItemRe.MatchString(line) && !strings.HasSuffix(line, ":") {
		return "", false
	}
	h := headTrimRe.ReplaceAllString(line, "")
	if h == "" || len([]rune(h)) > 70 || len(strings.Fields(h)) > 9 || strings.HasSuffix(h, ".") {
		return "", false
	}
	switch {
	case niceHeadRe.MatchString(h):
		return SectionNice, true
	case reqHeadRe.MatchString(h):
		return SectionRequired, true
	case otherHeadRe.MatchString(h):
		return SectionOther, true
	}
	return "", false
}

// sentences splits a line after ". ", "! " and "? ".
func sentences(line string) []string {
	var out []string
	start := 0
	for i := 0; i+1 < len(line); i++ {
		if (line[i] == '.' || line[i] == '!' || line[i] == '?') && line[i+1] == ' ' {
			out = append(out, strings.TrimSpace(line[start:i+1]))
			start = i + 2
		}
	}
	if rest := strings.TrimSpace(line[start:]); rest != "" {
		out = append(out, rest)
	}
	return out
}
