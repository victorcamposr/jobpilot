package source

import (
	"html"
	"regexp"
	"strings"
	"unicode/utf8"
)

var (
	scriptRe  = regexp.MustCompile(`(?is)<(script|style)[^>]*>.*?</(script|style)>`)
	commentRe = regexp.MustCompile(`(?s)<!--.*?-->`)
	liRe      = regexp.MustCompile(`(?i)<li[^>]*>`)
	blockRe   = regexp.MustCompile(`(?i)</?(p|div|br|ul|ol|li|h[1-6]|tr|table|section|article|header|footer|blockquote|pre|hr)\b[^>]*>`)
	tagRe     = regexp.MustCompile(`(?s)<[^>]*>`)
	spaceRe   = regexp.MustCompile(`[ \t\f\v\r\x{00a0}]+`)
	blankRe   = regexp.MustCompile(`\n{2,}`)
)

// StripHTML turns an HTML fragment into plain text, one block per line, with
// list items prefixed by "- ". It also accepts HTML that was escaped once
// (Greenhouse sends "&lt;p&gt;").
func StripHTML(s string) string {
	if !strings.Contains(s, "<") && strings.Contains(s, "&lt;") {
		s = html.UnescapeString(s)
	}
	s = commentRe.ReplaceAllString(s, "")
	s = scriptRe.ReplaceAllString(s, "")
	s = liRe.ReplaceAllString(s, "\n- ")
	s = blockRe.ReplaceAllString(s, "\n")
	s = tagRe.ReplaceAllString(s, "")
	s = html.UnescapeString(s)
	return tidy(s)
}

// tidy collapses spaces, trims every line and drops blank lines.
func tidy(s string) string {
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		lines[i] = strings.TrimSpace(spaceRe.ReplaceAllString(l, " "))
	}
	s = strings.Join(lines, "\n")
	s = blankRe.ReplaceAllString(s, "\n")
	return strings.TrimSpace(s)
}

var (
	cltRe = regexp.MustCompile(`\bCLT\b|(?i:\bregime\s+celetista\b)`)
	pjRe  = regexp.MustCompile(`\bPJ\b|(?i:\bpessoa\s+jur[ií]dica\b)`)
)

// DetectContract returns ContractCLT or ContractPJ when the text names exactly
// one of them, and "" when it names none or both.
func DetectContract(texts ...string) string {
	t := strings.Join(texts, "\n")
	clt, pj := cltRe.MatchString(t), pjRe.MatchString(t)
	switch {
	case clt && !pj:
		return ContractCLT
	case pj && !clt:
		return ContractPJ
	}
	return ""
}

var (
	remoteWordRe = regexp.MustCompile(`(?i)\b(remote|remoto|remota|anywhere|home[ -]office|teletrabalho|trabajo remoto)\b`)
	notRemoteRe  = regexp.MustCompile(`(?i)\b(h[ií]brido|hybrid|presencial|on[- ]?site|in[- ]office)\b`)
	remoteTextRe = regexp.MustCompile(`(?i)(100\s*%\s*(remoto|remote)|totalmente remot[oa]|fully remote|remote[- ]first|trabalho remoto|modelo de trabalho:?\s*remoto|modalidade:?\s*remot[oa]|work from anywhere)`)
)

// techTitleRe finds a software job title in English, Portuguese or Spanish.
var techTitleRe = regexp.MustCompile(`(?i)\b(desenvolvedor[a]?|desarrollador[a]?|developer|dev|engineer|engenheir[oa]|ingenier[oa]|software|back[- ]?end|full[- ]?stack|programador[a]?|golang|go|sre|devops|platform|plataforma|sistemas|systems|tech lead|cloud)\b`)

// TechTitle reports whether a job title looks like a software job. Career
// page sources use it to skip opening the page of every other job.
func TechTitle(title string) bool { return techTitleRe.MatchString(title) }

// DetectRemote decides whether a posting is remote from its short fields
// (location, title, workplace) and, when those say nothing, from strong
// phrases in the description.
func DetectRemote(short []string, description string) bool {
	s := strings.Join(short, " | ")
	if notRemoteRe.MatchString(s) && !remoteWordRe.MatchString(s) {
		return false
	}
	if remoteWordRe.MatchString(s) {
		return true
	}
	if notRemoteRe.MatchString(s) {
		return false
	}
	return remoteTextRe.MatchString(description)
}

// splitLocation breaks "São Paulo, Brazil; Remote - LATAM" into hints.
func splitLocation(s string) []string {
	f := strings.FieldsFunc(s, func(r rune) bool {
		return r == ',' || r == ';' || r == '|' || r == '/' || r == '(' || r == ')'
	})
	var out []string
	for _, x := range f {
		for _, y := range strings.Split(x, " - ") {
			if y = strings.TrimSpace(y); y != "" {
				out = append(out, y)
			}
		}
	}
	return out
}

func appendUnique(dst []string, xs ...string) []string {
	for _, x := range xs {
		x = strings.TrimSpace(x)
		if x == "" {
			continue
		}
		dup := false
		for _, d := range dst {
			if strings.EqualFold(d, x) {
				dup = true
				break
			}
		}
		if !dup {
			dst = append(dst, x)
		}
	}
	return dst
}

func joinNonEmpty(sep string, xs ...string) string {
	var out []string
	for _, x := range xs {
		if x = strings.TrimSpace(x); x != "" {
			out = append(out, x)
		}
	}
	return strings.Join(out, sep)
}

// fixMojibake repairs text that was UTF-8, decoded as Latin-1 and encoded
// again ("â\u0080\u0094" for an em dash), as RemoteOK sends some fields. Text
// that is not in that shape comes back unchanged.
func fixMojibake(s string) string {
	b := make([]byte, 0, len(s))
	high := false
	for _, r := range s {
		if r > 0xFF {
			return s
		}
		if r >= 0x80 {
			high = true
		}
		b = append(b, byte(r))
	}
	if !high || !utf8.Valid(b) {
		return s
	}
	return string(b)
}

// stripFlags removes flag emoji (pairs of regional indicator letters).
func stripFlags(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= 0x1F1E6 && r <= 0x1F1FF {
			return -1
		}
		return r
	}, s)
}
