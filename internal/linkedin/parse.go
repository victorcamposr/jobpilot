package linkedin

import (
	"encoding/json"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/victorcamposr/jobpilot/internal/source"
)

// SourceName is the name of the LinkedIn source and apply platform.
const SourceName = "linkedin"

// Card is one entry of the results list, as read from the page.
type Card struct {
	ID    string   `json:"id"`
	Lines []string `json:"lines"`
}

// Detail is the posting panel (or the posting page), as read from the page.
type Detail struct {
	URL          string   `json:"url"`
	DocTitle     string   `json:"docTitle"`
	JobID        string   `json:"jobId"`
	Company      string   `json:"company"`
	Title        string   `json:"title"`
	Meta         []string `json:"meta"`  // location · posted · applicants
	Lines        []string `json:"lines"` // every line of the top card
	ApplyLabel   string   `json:"applyLabel"`
	ApplyText    string   `json:"applyText"`
	ApplyHref    string   `json:"applyHref"`
	Description  string   `json:"description"`
	AlreadyText  string   `json:"alreadyText"`  // "Applied 2 days ago" and the like
	ClosedText   string   `json:"closedText"`   // "No longer accepting applications"
	HasTopCard   bool     `json:"hasTopCard"`   // the anchor of the panel was found
	CompanyLinks []string `json:"companyLinks"` // hrefs of the company links
	Chips        []string `json:"chips"`        // short labels of the top card
}

// Workplace types.
const (
	WorkplaceRemote = "remote"
	WorkplaceHybrid = "hybrid"
	WorkplaceOnSite = "on-site"
)

// Posting is a normalized LinkedIn posting.
type Posting struct {
	ID          string    `json:"id"`
	URL         string    `json:"url"` // linkedin.com/jobs/view/<id>/
	Title       string    `json:"title"`
	Company     string    `json:"company"`
	Location    string    `json:"location"`
	Workplace   string    `json:"workplace,omitempty"`
	EasyApply   bool      `json:"easy_apply"`
	ExternalURL string    `json:"external_url,omitempty"`
	PostedAt    time.Time `json:"posted_at,omitzero"`
	PostedText  string    `json:"posted_text,omitempty"`
	Applicants  int       `json:"applicants,omitempty"`
	// ApplicantsOver is true for "over 100 applicants".
	ApplicantsOver bool   `json:"applicants_over,omitempty"`
	AlreadyApplied bool   `json:"already_applied,omitempty"`
	Closed         bool   `json:"closed,omitempty"`
	Description    string `json:"-"`
}

// ViewURL is the posting page of a job id.
func ViewURL(id string) string { return "https://www.linkedin.com/jobs/view/" + id + "/" }

var (
	viewIDRe    = regexp.MustCompile(`linkedin\.com/(?:comm/)?jobs/view/(?:[^/?#]*-)?(\d{6,})`)
	currentIDRe = regexp.MustCompile(`[?&]currentJobId=(\d{6,})`)
)

// JobID returns the LinkedIn job id in a posting or search URL.
func JobID(raw string) string {
	if m := viewIDRe.FindStringSubmatch(raw); m != nil {
		return m[1]
	}
	if m := currentIDRe.FindStringSubmatch(raw); m != nil {
		return m[1]
	}
	return ""
}

// IsJobURL reports whether raw is a LinkedIn posting page.
func IsJobURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	h := strings.ToLower(u.Hostname())
	return (h == "linkedin.com" || strings.HasSuffix(h, ".linkedin.com")) && JobID(raw) != ""
}

// ExternalTarget resolves the destination of an apply link: LinkedIn wraps
// it in /safety/go/?url=... or /redir/redirect?url=...; a direct link is
// returned as it is. Links that stay on LinkedIn give "".
func ExternalTarget(href string) string {
	href = strings.TrimSpace(href)
	if href == "" || strings.HasPrefix(href, "#") || strings.HasPrefix(strings.ToLower(href), "javascript:") {
		return ""
	}
	u, err := url.Parse(href)
	if err != nil {
		return ""
	}
	if u.Host == "" {
		u, _ = url.Parse("https://www.linkedin.com" + u.Path + "?" + u.RawQuery)
	}
	h := strings.ToLower(u.Hostname())
	onLinkedIn := h == "linkedin.com" || strings.HasSuffix(h, ".linkedin.com")
	if !onLinkedIn {
		return u.String()
	}
	for _, k := range []string{"url", "target", "dest"} {
		if v := u.Query().Get(k); v != "" {
			t, err := url.Parse(v)
			if err == nil && (t.Scheme == "http" || t.Scheme == "https") && t.Host != "" {
				return t.String()
			}
		}
	}
	return ""
}

var (
	easyApplyRe  = regexp.MustCompile(`(?i)(candidatura simplificada|easy apply|solicitud sencilla)`)
	externalRe   = regexp.MustCompile(`(?i)(site da empresa|company website|company site|sitio web de la empresa|candidatar-se|^apply$|^apply\b)`)
	remoteRe     = regexp.MustCompile(`(?i)^(remot[oa]|remote|en remoto)$|\((remot[oa]|remote)\)`)
	hybridRe     = regexp.MustCompile(`(?i)^(h[íi]brid[oa]|hybrid)$|\((h[íi]brid[oa]|hybrid)\)`)
	onSiteRe     = regexp.MustCompile(`(?i)^(presencial|on-?site|in-?person)$|\((presencial|on-?site)\)`)
	postedRe     = regexp.MustCompile(`(?i)(?:h[áa]\s+(\d+|um|uma|mais de um|mais de uma)\s+(minutos?|horas?|dias?|semanas?|m[eê]s(?:es)?|anos?)|(\d+|an?|one)\s+(minutes?|hours?|days?|weeks?|months?|years?)\s+ago|hace\s+(\d+|un|una)\s+(minutos?|horas?|d[íi]as?|semanas?|mes(?:es)?|años?))`)
	applicantsRe = regexp.MustCompile(`(?i)(mais de |over |more than |m[áa]s de )?(\d[\d.,]*)\s+(candidaturas?|candidatos?|applicants?|people clicked apply|pessoas clicaram|personas)`)
	alreadyRe    = regexp.MustCompile(`(?i)(candidatura (foi )?enviada|your application was sent|application sent|tu solicitud se ha enviado|candidatou-se|voc[eê] se candidatou|applied\s+\d+\s+\w+\s+ago|^applied\b|application submitted|solicitud enviada)`)
	closedRe     = regexp.MustCompile(`(?i)(n[ãa]o (est[áa] mais )?aceita(ndo)? candidaturas|no longer accepting applications|ya no se aceptan solicitudes)`)
)

// Workplace returns the workplace type a line of text names, or "".
func Workplace(line string) string {
	l := strings.TrimSpace(line)
	switch {
	case remoteRe.MatchString(l):
		return WorkplaceRemote
	case hybridRe.MatchString(l):
		return WorkplaceHybrid
	case onSiteRe.MatchString(l):
		return WorkplaceOnSite
	}
	return ""
}

// ParsePosted turns "há 4 dias" or "2 weeks ago" into a time before now.
func ParsePosted(text string, now time.Time) (time.Time, bool) {
	m := postedRe.FindStringSubmatch(text)
	if m == nil {
		return time.Time{}, false
	}
	num, unit := m[1], m[2]
	if num == "" {
		num, unit = m[3], m[4]
	}
	if num == "" {
		num, unit = m[5], m[6]
	}
	n, err := strconv.Atoi(num)
	if err != nil {
		n = 1 // "um", "a", "one", "mais de um"
	}
	u := strings.ToLower(unit)
	var d time.Duration
	switch {
	case strings.HasPrefix(u, "min"):
		d = time.Duration(n) * time.Minute
	case strings.HasPrefix(u, "hor") || strings.HasPrefix(u, "hour"):
		d = time.Duration(n) * time.Hour
	case strings.HasPrefix(u, "di") || strings.HasPrefix(u, "dí") || strings.HasPrefix(u, "day"):
		d = time.Duration(n) * 24 * time.Hour
	case strings.HasPrefix(u, "sem") || strings.HasPrefix(u, "week"):
		d = time.Duration(n) * 7 * 24 * time.Hour
	case strings.HasPrefix(u, "m") && !strings.HasPrefix(u, "min"):
		d = time.Duration(n) * 30 * 24 * time.Hour
	default:
		d = time.Duration(n) * 365 * 24 * time.Hour
	}
	return now.Add(-d), true
}

// ParseApplicants reads "62 candidaturas" or "Over 100 applicants".
func ParseApplicants(text string) (n int, over bool, ok bool) {
	m := applicantsRe.FindStringSubmatch(text)
	if m == nil {
		return 0, false, false
	}
	digits := strings.NewReplacer(".", "", ",", "").Replace(m[2])
	n, err := strconv.Atoi(digits)
	if err != nil {
		return 0, false, false
	}
	return n, m[1] != "", true
}

// Normalize builds a posting from the panel, with the card as a fallback.
func Normalize(d Detail, c Card, now time.Time) Posting {
	p := Posting{ID: d.JobID, Title: clean(d.Title), Company: clean(d.Company)}
	if p.ID == "" {
		p.ID = c.ID
	}
	if p.ID == "" {
		p.ID = JobID(d.URL)
	}
	p.URL = ViewURL(p.ID)
	docTitle, docCompany := splitDocTitle(d.DocTitle)
	if p.Title == "" {
		p.Title = docTitle
	}
	if p.Company == "" {
		p.Company = docCompany
	}
	cardTitle, cardCompany, cardLocation := cardFields(c)
	if p.Title == "" {
		p.Title = cardTitle
	}
	if p.Company == "" {
		p.Company = cardCompany
	}

	for i, part := range d.Meta {
		part = clean(part)
		switch {
		case part == "":
		case postedRe.MatchString(part):
			p.PostedText = part
			p.PostedAt, _ = ParsePosted(part, now)
		case applicantsRe.MatchString(part):
			p.Applicants, p.ApplicantsOver, _ = ParseApplicants(part)
		case i == 0 && p.Location == "":
			p.Location = part
		}
	}
	if p.Location == "" {
		p.Location = cardLocation
	}
	for _, l := range append(append(append([]string{}, d.Chips...), d.Lines...), c.Lines...) {
		if w := Workplace(l); w != "" {
			p.Workplace = w
			break
		}
	}
	if p.Workplace == "" {
		p.Workplace = Workplace(p.Location)
	}
	// "Brasil (Remoto)" in the card: keep the place, drop the type.
	if i := strings.Index(p.Location, " ("); i > 0 {
		if Workplace(p.Location[i:]) != "" {
			p.Location = strings.TrimSpace(p.Location[:i])
		}
	}

	label := d.ApplyLabel + " " + d.ApplyText
	switch {
	case easyApplyRe.MatchString(label):
		p.EasyApply = true
	default:
		if t := ExternalTarget(d.ApplyHref); t != "" {
			p.ExternalURL = t
		}
	}
	if !p.EasyApply && p.ExternalURL == "" && strings.TrimSpace(label) == "" {
		// No apply button read: trust the card's Easy Apply marker.
		for _, l := range c.Lines {
			if easyApplyRe.MatchString(l) {
				p.EasyApply = true
			}
		}
	}
	p.AlreadyApplied = d.AlreadyText != "" && alreadyRe.MatchString(d.AlreadyText)
	p.Closed = d.ClosedText != "" && closedRe.MatchString(d.ClosedText)
	p.Description = strings.TrimSpace(d.Description)
	return p
}

// Channel is how one applies to the posting: "easy_apply", "external" or
// "" when the apply button was not found.
func (p Posting) Channel() string {
	switch {
	case p.EasyApply:
		return "easy_apply"
	case p.ExternalURL != "":
		return "external"
	}
	return ""
}

// Job converts the posting into a source job. Easy Apply jobs apply on
// their LinkedIn page; the others on the external page, so the same opening
// listed by its ATS is stored once and handled by that ATS's adapter.
func (p Posting) Job() source.Job {
	apply := p.URL
	if !p.EasyApply && p.ExternalURL != "" {
		apply = p.ExternalURL
	}
	var countries []string
	if p.Location != "" {
		countries = []string{p.Location}
	}
	j := source.Job{
		Source:      SourceName,
		ExternalID:  p.ID,
		Company:     p.Company,
		Title:       p.Title,
		Location:    p.Location,
		Remote:      p.Workplace == WorkplaceRemote,
		Countries:   countries,
		Description: p.Description,
		ApplyURL:    apply,
		PostedAt:    p.PostedAt,
		Contract:    source.DetectContract(p.Title, p.Description),
	}
	if b, err := json.Marshal(p); err == nil {
		j.Raw = b
	}
	return j
}

// RawPosting reads the posting back from a stored job's raw JSON.
func RawPosting(raw []byte) (Posting, bool) {
	var p Posting
	if len(raw) == 0 || json.Unmarshal(raw, &p) != nil || p.ID == "" {
		return Posting{}, false
	}
	return p, true
}

func clean(s string) string { return strings.Join(strings.Fields(s), " ") }

// splitDocTitle reads "Title | Company | LinkedIn".
func splitDocTitle(t string) (title, company string) {
	parts := strings.Split(t, " | ")
	if len(parts) < 3 || !strings.Contains(parts[len(parts)-1], "LinkedIn") {
		return "", ""
	}
	return clean(strings.Join(parts[:len(parts)-2], " | ")), clean(parts[len(parts)-2])
}

// noise are card lines that are not title, company or place.
var noise = regexp.MustCompile(`(?i)(candidatura simplificada|easy apply|promovid|promoted|avaliando candidaturas|actively reviewing|ex-funcion|alumni|trabalham aqui|work here|conex|connection|seja uma das primeiras|be an early applicant|verifica|verified|^h[áa] \d|\bago$|^\d+ (candidat|applicant)|visualizad|viewed|salv|saved|\(verificad|r\$|us\$|\$\d|/m[eê]s|/yr|/hr)`)

// cardFields reads title, company and place from a card: the first three
// lines that are not markers.
func cardFields(c Card) (title, company, location string) {
	var keep []string
	seen := map[string]bool{}
	for _, l := range c.Lines {
		l = clean(l)
		if l == "" || seen[l] || noise.MatchString(l) {
			continue
		}
		seen[l] = true
		keep = append(keep, l)
	}
	get := func(i int) string {
		if i < len(keep) {
			return keep[i]
		}
		return ""
	}
	return get(0), get(1), get(2)
}
