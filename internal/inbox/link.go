package inbox

import (
	"net/url"
	"regexp"
	"strings"

	"github.com/victorcamposr/jobpilot/internal/store"
)

// platformDomains maps a sender domain (or a part of it) to the hiring
// platform that sends on behalf of companies.
var platformDomains = []struct{ part, platform string }{
	{"greenhouse-mail.io", "greenhouse"},
	{"greenhouse.io", "greenhouse"},
	{"ashbyhq.com", "ashby"},
	{"lever.co", "lever"},
	{"inhire.app", "inhire"},
	{"inhire.com.br", "inhire"},
	{"gupy.io", "gupy"},
	{"gupy.com.br", "gupy"},
	{"linkedin.com", "linkedin"},
}

// PlatformOf returns the hiring platform of a sender address, or "".
func PlatformOf(address string) string {
	at := strings.LastIndexByte(address, '@')
	if at < 0 {
		return ""
	}
	dom := strings.ToLower(address[at+1:])
	for _, p := range platformDomains {
		if dom == p.part || strings.HasSuffix(dom, "."+p.part) {
			return p.platform
		}
	}
	return ""
}

// platformOfURL tells the platform of an apply URL.
func platformOfURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	h := strings.ToLower(u.Hostname())
	for _, p := range []struct{ part, platform string }{
		{"greenhouse.io", "greenhouse"}, {"ashbyhq.com", "ashby"}, {"lever.co", "lever"},
		{"inhire.app", "inhire"}, {"inhire.com.br", "inhire"}, {"gupy.io", "gupy"}, {"linkedin.com", "linkedin"},
	} {
		if h == p.part || strings.HasSuffix(h, "."+p.part) {
			return p.platform
		}
	}
	return ""
}

var (
	nonWord = regexp.MustCompile(`[^a-z0-9]+`)
	// companyNoise is dropped from a company name before matching.
	companyNoise = map[string]bool{
		"ltda": true, "ltd": true, "inc": true, "sa": true, "s": true, "a": true, "llc": true, "gmbh": true, "corp": true,
		"corporation": true, "co": true, "company": true, "tecnologia": true, "technologies": true, "technology": true,
		"tech": true, "brasil": true, "brazil": true, "group": true, "grupo": true, "labs": true, "software": true,
		"solutions": true, "solucoes": true, "io": true, "the": true, "me": true, "eireli": true, "holding": true,
		"servicos": true, "services": true, "digital": true, "global": true, "hq": true, "de": true, "do": true, "da": true,
	}
	// mailHosts are sender domains that say nothing about the company.
	mailHosts = map[string]bool{
		"gmail": true, "outlook": true, "hotmail": true, "yahoo": true, "icloud": true, "live": true, "mail": true,
		"email": true, "e": true, "em": true, "noreply": true, "no": true, "reply": true, "notifications": true,
		"careers": true, "jobs": true, "recruiting": true, "talent": true, "hire": true, "us": true, "eu": true,
		"com": true, "br": true, "net": true, "org": true, "app": true, "co": true, "io": true,
	}
	// titleNoise are title words that do not tell two jobs apart.
	titleNoise = map[string]bool{
		"senior": true, "sr": true, "pleno": true, "junior": true, "jr": true, "engineer": true, "engenheiro": true,
		"engenheira": true, "developer": true, "desenvolvedor": true, "desenvolvedora": true, "software": true,
		"remote": true, "remoto": true, "the": true, "and": true, "de": true, "da": true, "do": true, "em": true,
		"para": true, "with": true, "for": true, "brazil": true, "brasil": true, "latam": true, "ii": true, "iii": true,
	}
)

func words(s string) []string {
	return strings.Fields(nonWord.ReplaceAllString(fold(s), " "))
}

// companyKey is the comparable form of a company name ("" when nothing
// distinctive is left). What follows a bar is a slogan.
func companyKey(name string) string {
	if head, _, ok := strings.Cut(name, "|"); ok && strings.TrimSpace(head) != "" {
		name = head
	}
	var out []string
	for _, w := range words(name) {
		if !companyNoise[w] {
			out = append(out, w)
		}
	}
	k := strings.Join(out, " ")
	if len(strings.ReplaceAll(k, " ", "")) < 3 {
		return ""
	}
	return k
}

// containsWords reports whether hay (folded words joined by spaces) holds
// key as whole words.
func containsWords(hay, key string) bool {
	if key == "" {
		return false
	}
	return strings.Contains(" "+hay+" ", " "+key+" ")
}

// domainLabels are the distinctive labels of a sender domain
// ("talent.acme-corp.com" gives "acme corp", "acmecorp").
func domainLabels(address string) []string {
	at := strings.LastIndexByte(address, '@')
	if at < 0 {
		return nil
	}
	var out []string
	for _, l := range strings.Split(strings.ToLower(address[at+1:]), ".") {
		if mailHosts[l] || len(l) < 3 {
			continue
		}
		out = append(out, l)
	}
	return out
}

// tenantOf is the company's own subdomain on a hiring platform that gives each
// one its own ("acme" in https://acme.inhire.app/...), which also names the
// mailbox its e-mails come from. "" for the others.
func tenantOf(applyURL string) string {
	u, err := url.Parse(applyURL)
	if err != nil {
		return ""
	}
	switch platformOfURL(applyURL) {
	case "inhire", "gupy":
	default:
		return ""
	}
	labels := strings.Split(strings.ToLower(u.Hostname()), ".")
	if len(labels) < 3 || len(labels[0]) < 3 || mailHosts[labels[0]] || labels[0] == "www" || labels[0] == "portal" {
		return ""
	}
	return strings.ReplaceAll(labels[0], "-", "")
}

// namesTitle reports whether the words of a text hold a whole job title, one
// long enough to tell the posting by itself.
func namesTitle(textWords, title string) bool {
	ws := words(title)
	return len(ws) >= 3 && containsWords(textWords, strings.Join(ws, " "))
}

// Match is the application an e-mail was linked to.
type Match struct {
	Job      *store.AppliedJob // nil: no application matched
	Platform string            // of the sender
	Company  string            // as named by the matched job or the sender
	Score    int
}

// Linker links e-mails to the applications in the database.
type Linker struct {
	Jobs []store.AppliedJob
}

// Link finds the application an e-mail is about. A company name in the
// sender's domain or name counts most, then in the subject, then in the
// body; the platform and the job title words break ties. Jobs applied to
// (or waiting on an answer) come first, and one of them is also found by its
// whole title in the subject when the body names the company (an interview
// tool writes on the company's behalf); a job still in the queue or
// skipped is taken only on a strong sign (the sender's domain or name, or
// the subject of a hiring platform's e-mail), since an e-mail may confirm
// an application made by hand.
func (l *Linker) Link(m Message) Match {
	res := Match{Platform: PlatformOf(m.Address)}
	sender := strings.Join(words(m.Sender), " ")
	subject := strings.Join(words(m.Subject), " ")
	body := m.Text
	if len(body) > 4000 {
		body = body[:4000]
	}
	bodyW := strings.Join(words(body), " ")
	labels := domainLabels(m.Address)
	if res.Platform != "" {
		// The platform's domain says nothing about the company; the
		// mailbox name often does (acme@mail.platform.example).
		labels = localLabels(m.Address)
		if at := strings.LastIndexByte(m.Address, '@'); at > 0 {
			labels = append(labels, strings.NewReplacer("-", "", ".", "", "_", "").Replace(strings.ToLower(m.Address[:at])))
		}
	}
	var best [2]struct {
		job   *store.AppliedJob
		score int
	}
	for i := range l.Jobs {
		j := &l.Jobs[i]
		key, tenant := companyKey(j.Company), ""
		if res.Platform != "" {
			tenant = tenantOf(j.ApplyURL)
		}
		if key == "" && tenant == "" {
			continue
		}
		flat := strings.ReplaceAll(key, " ", "")
		base := 0
		for _, d := range labels {
			d = strings.ReplaceAll(d, "-", "")
			if (flat != "" && d == flat) || (len(flat) >= 5 && strings.HasPrefix(d, flat)) || (tenant != "" && d == tenant) {
				base = 10
			}
		}
		switch {
		case base >= 10:
		case containsWords(sender, key):
			base = 8
		case containsWords(subject, key):
			base = 6
		case containsWords(bodyW, key):
			base = 3
		}
		if base == 0 {
			continue
		}
		jp := j.Platform
		if jp == "" {
			jp = platformOfURL(j.ApplyURL)
		}
		samePlatform := res.Platform != "" && jp == res.Platform
		// Title words: one in the subject counts twice (two postings of
		// one company differ there).
		hits := 0
		for _, w := range words(j.Title) {
			if len(w) < 3 || titleNoise[w] {
				continue
			}
			switch {
			case containsWords(subject, w):
				hits += 2
			case containsWords(bodyW, w):
				hits++
			}
		}
		titled := namesTitle(subject, j.Title)
		if titled {
			hits += 3
		}
		tier := 0
		switch j.Status {
		case store.StatusApplied, store.StatusNeedsOwner, store.StatusNeedsInput, store.StatusFailed, store.StatusPaused:
			// A company named only in the body needs the platform and
			// a title word too, or its whole title in the subject.
			if base < 6 && !titled && (!samePlatform || hits == 0) {
				continue
			}
		default:
			if base < 8 && (base < 6 || res.Platform == "") {
				continue
			}
			tier = 1
		}
		score := base + min(hits, 6)
		if samePlatform {
			score += 2
		}
		if j.Status == store.StatusSkipped {
			score-- // the same posting may also wait in the queue
		}
		if score > best[tier].score {
			best[tier].job, best[tier].score = j, score
		}
	}
	for _, b := range best {
		if b.job != nil {
			res.Job, res.Score, res.Company = b.job, b.score, b.job.Company
			return res
		}
	}
	res.Company = senderCompany(m, res.Platform)
	return res
}

// genericLocal are mailbox names that do not name a company.
var genericLocal = map[string]bool{
	"no": true, "noreply": true, "reply": true, "do": true, "not": true, "donotreply": true, "notifications": true,
	"notification": true, "jobs": true, "careers": true, "talent": true, "recruiting": true, "hiring": true, "hello": true,
	"info": true, "support": true, "mail": true, "team": true, "vagas": true, "contato": true, "candidates": true,
	"applications": true, "messages": true, "noreplay": true, "alerts": true, "jobalerts": true,
}

// localLabels are the distinctive parts of an address's mailbox name.
func localLabels(address string) []string {
	at := strings.LastIndexByte(address, '@')
	if at <= 0 {
		return nil
	}
	var out []string
	for _, p := range strings.FieldsFunc(strings.ToLower(address[:at]), func(r rune) bool { return r == '.' || r == '_' || r == '+' || r == '-' }) {
		if len(p) >= 3 && !genericLocal[p] {
			out = append(out, p)
		}
	}
	return out
}

var (
	// linkedInCompanyRe reads the company of LinkedIn's application e-mails.
	linkedInCompanyRe = regexp.MustCompile(`(?i)(?:enviada (?:a|à|para)|sent to|viewed by|visualizada (?:pela|por)|\bat)\s+(.+?)\s*$`)
	senderNoiseRe     = regexp.MustCompile(`(?i)\b(hiring team|recruiting team|talent( acquisition)?( team)?|recruitment|careers|jobs|via \w+|equipe( de)?|recrutamento|time de|people|rh|no-?reply|notifications?|team)\b`)
)

// senderCompany guesses the company an unlinked e-mail is from.
func senderCompany(m Message, platform string) string {
	if platform == "linkedin" {
		if mm := linkedInCompanyRe.FindStringSubmatch(m.Subject); mm != nil {
			return strings.TrimSpace(mm[1])
		}
		return ""
	}
	name := strings.TrimSpace(senderNoiseRe.ReplaceAllString(m.Sender, " "))
	name = strings.Trim(strings.Join(strings.Fields(name), " "), " -|·,")
	return name
}

var (
	// jobMailRe marks a subject about an application or a hiring process.
	jobMailRe = re(`\b(candidatura|candidato|candidata|vaga|processo seletivo|selecao|entrevista|recrutamento|` +
		`teste tecnico|desafio tecnico|proxima etapa|proximos passos|etapa|application|applying|applied|interview|position|candidate|` +
		`recruit|hiring|assessment|next steps?|job offer|offer letter|proposta de (emprego|trabalho)|your profile|seu perfil)`)
	// alertRe marks job alerts and newsletters, which are never replies.
	alertRe = re(`(vagas? (recomendadas|para voce|que combinam|parecidas|semelhantes|em destaque|novas)|novas vagas|` +
		`\d+\+? (novas )?vagas|new jobs?\b|job alert|jobs? (for you|you may|similar|matching)|recommended jobs|` +
		`alerta de vaga|newsletter|webinar|top jobs|vagas da semana|is hiring|esta contratando|estao contratando|` +
		`people (also )?viewed|viewed your profile|visualizou (o )?seu perfil|apareceu em|appeared in|` +
		`curso|course|desconto|discount|promo)`)
	// accountMailRe marks account e-mails of the platforms: codes and
	// passwords.
	accountMailRe = re(`(security code|codigo de (seguranca|verificacao|acesso)|verification code|` +
		`password|senha|sign[- ]in|login|two[- ]factor)`)
	// addressCheckRe marks an address or account check, kept only from a
	// hiring platform or about an application (inbox --act opens its link).
	addressCheckRe = re(`(verify your (e-?mail|account)|confirm(e)? (your|seu|o seu) (e-?mail|endereco)|` +
		`(ative|activate|activa) (sua |your |tu )?(conta|account|cuenta)|confirma tu correo)`)
	// bulkSenderRe marks a mailbox that sends in bulk (no person writes
	// from it).
	bulkSenderRe = re(`^(no-?reply|do-?not-?reply|newsletters?|news|marketing|mkt|promo|ofertas|comunicados?|hello|info|notifications?)\b`)
	// replyRe marks the subject of a reply about one's own application,
	// which an e-mail linked to no application needs to be kept.
	replyRe = re(`(sua candidatura|your application|seu processo|processo seletivo|entrevista|interview|next steps?|` +
		`proxim[oa]s? (etapa|passo)|candidatura (para|a vaga|na vaga)|application (to|for)|teste tecnico|desafio tecnico|assessment|` +
		`thank(s| you) for applying|obrigad[oa] por se candidatar)`)
	// linkedInReplyRe: LinkedIn mails that are about an application.
	linkedInReplyRe = re(`(candidatura|application|applied|candidatou|update on your|atualizacao sobre)`)
)

// Relevant tells, from the list preview, whether an e-mail may be about an
// application and is worth opening.
func (l *Linker) Relevant(m Message) bool {
	subject := fold(m.Subject)
	if alertRe.MatchString(subject) || accountMailRe.MatchString(subject) {
		return false
	}
	if addressCheckRe.MatchString(subject) {
		p := PlatformOf(m.Address)
		return (p != "" && p != "linkedin") || l.Link(m).Job != nil || jobMailRe.MatchString(subject)
	}
	switch p := PlatformOf(m.Address); p {
	case "linkedin":
		return linkedInReplyRe.MatchString(subject)
	case "":
	default:
		return true
	}
	if l.Link(m).Job != nil {
		return true
	}
	return jobMailRe.MatchString(subject)
}
