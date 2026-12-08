package login

import (
	"context"
	"encoding/json"
	"errors"
	"html"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/go-rod/rod"

	"github.com/victorcamposr/jobpilot/internal/guard"
)

// OutlookURL is the inbox of Outlook web.
const OutlookURL = "https://outlook.live.com/mail/0/"

// Mailbox reads verification e-mails from Outlook web in the jobpilot
// browser (signed in by the "outlook" site).
type Mailbox struct {
	Browser Pages
	URL     string        // default OutlookURL
	Wait    time.Duration // how long to wait for the e-mail (default 2 minutes)
	Poll    time.Duration // between two looks at the inbox (default 10 s)
	// Window is how old an e-mail may be (default 10 minutes).
	Window time.Duration
	Now    func() time.Time
	// Account is the mailbox's e-mail; when set, the inbox must show it.
	Account string
	// In matches the inbox URL of a signed-in visit (default Outlook web).
	In *regexp.Regexp
}

func (m *Mailbox) now() time.Time {
	if m.Now != nil {
		return m.Now()
	}
	return time.Now()
}

// Errors of the mailbox.
var (
	ErrMailSignedOut = errors.New("the Outlook web mailbox is not signed in (run jobpilot login outlook)")
	ErrNoMail        = errors.New("no verification e-mail arrived")
	ErrWrongMailbox  = errors.New("the Outlook web mailbox is signed in to another account")
)

var outlookIn = regexp.MustCompile(`outlook\.live\.com/mail`)

// mail is one message of the inbox list.
type mail struct {
	ID   string `json:"id"`
	Text string `json:"text"`
}

const listJS = `() => {
  const items = [...document.querySelectorAll('[role="listbox"] [role="option"], div[data-convid]')];
  const seen = new Set();
  const out = [];
  items.forEach((el, i) => {
    if (seen.has(el)) return;
    seen.add(el);
    const id = 'mail-' + i;
    el.setAttribute('data-jp-mail', id);
    const t = ((el.getAttribute('aria-label') || '') + ' \n ' + (el.innerText || '')).replace(/\s+/g, ' ').trim();
    if (t) out.push({id, text: t.slice(0, 600)});
  });
  return out;
}`

const bodyJS = `() => {
  const sel = ['[aria-label="Message body"]', '[aria-label="Corpo da mensagem"]', 'div[role="document"]', '[role="main"]'];
  for (const s of sel) {
    const el = document.querySelector(s);
    if (el && el.innerText && el.innerText.trim().length > 20) return el.innerText;
  }
  return document.body ? document.body.innerText : '';
}`

// Code waits for the newest e-mail from a sender that arrived after since
// (and within Window) and returns the verification code in it.
func (m *Mailbox) Code(ctx context.Context, from *regexp.Regexp, since time.Time) (string, error) {
	return m.code(ctx, from, since, ExtractCode)
}

// CodeOfLength is Code for a code of exactly n letters or digits, such as
// the 8-character security code of Greenhouse.
func (m *Mailbox) CodeOfLength(ctx context.Context, from *regexp.Regexp, since time.Time, n int) (string, error) {
	if n <= 0 {
		return m.Code(ctx, from, since)
	}
	return m.code(ctx, from, since, func(text string) (string, bool) { return ExtractAlnumCode(text, n) })
}

func (m *Mailbox) code(ctx context.Context, from *regexp.Regexp, since time.Time, extract func(string) (string, bool)) (string, error) {
	url := m.URL
	if url == "" {
		url = OutlookURL
	}
	wait, poll, window := m.Wait, m.Poll, m.Window
	if wait == 0 {
		wait = 2 * time.Minute
	}
	if poll == 0 {
		poll = 10 * time.Second
	}
	if window == 0 {
		window = 10 * time.Minute
	}
	if limit := m.now().Add(-window); since.Before(limit) {
		since = limit
	}
	page, err := m.Browser.NewPage()
	if err != nil {
		return "", err
	}
	defer page.Close()
	page = page.Context(ctx)
	deadline := m.now().Add(wait)
	for first := true; ; first = false {
		if !first {
			if m.now().After(deadline) {
				return "", ErrNoMail
			}
			if err := guard.Sleep(ctx, poll); err != nil {
				return "", err
			}
		}
		if err := page.Navigate(url); err != nil {
			return "", err
		}
		_ = page.Timeout(30 * time.Second).WaitLoad()
		_ = page.Timeout(10*time.Second).WaitDOMStable(time.Second, 0)
		_ = guard.Sleep(ctx, 2*time.Second)
		info, err := page.Info()
		in := m.In
		if in == nil {
			in = outlookIn
		}
		if err == nil && !in.MatchString(info.URL) {
			return "", ErrMailSignedOut
		}
		if first && m.Account != "" && !AccountShown(ctx, page, m.Account) {
			return "", ErrWrongMailbox
		}
		code, err := m.scan(ctx, page, from, since, extract)
		if err != nil || code != "" {
			return code, err
		}
	}
}

// scan looks at the list once.
func (m *Mailbox) scan(ctx context.Context, page *rod.Page, from *regexp.Regexp, since time.Time, extract func(string) (string, bool)) (string, error) {
	res, err := page.Timeout(10 * time.Second).Eval(listJS)
	if err != nil {
		return "", nil
	}
	var list []mail
	if err := json.Unmarshal([]byte(res.Value.JSON("", "")), &list); err != nil {
		return "", nil
	}
	now := m.now()
	for _, it := range list {
		if !from.MatchString(it.Text) {
			continue
		}
		at, ok := ListTime(it.Text, now)
		if !ok || at.Before(since.Truncate(time.Minute)) {
			continue
		}
		// The code is often in the subject or the preview already.
		if c, ok := extract(it.Text); ok {
			return c, nil
		}
		el, err := page.Timeout(5 * time.Second).Element(`[data-jp-mail="` + it.ID + `"]`)
		if err != nil {
			continue
		}
		if err := el.CancelTimeout().Timeout(5*time.Second).Click("left", 1); err != nil {
			continue
		}
		_ = guard.Sleep(ctx, 2500*time.Millisecond)
		body, err := page.Timeout(10 * time.Second).Eval(bodyJS)
		if err != nil {
			continue
		}
		if c, ok := extract(body.Value.String()); ok {
			return c, nil
		}
	}
	return "", nil
}

// clockRe finds the time of a message sent today ("10:42", "10:42 AM").
var (
	clockRe = regexp.MustCompile(`(?i)\b([01]?\d|2[0-3]):([0-5]\d)(\s*([ap])\.?\s?m\.?)?\b`)
	// dayRe marks an older message: a weekday or a date.
	dayRe = regexp.MustCompile(`(?i)\b(mon|tue|wed|thu|fri|sat|sun|seg|ter|qua|qui|sex|s[aá]b|dom|yesterday|ontem)\b\.?|\b\d{1,2}/\d{1,2}(/\d{2,4})?\b`)
)

// ListTime reads when a message of the inbox list arrived. Outlook shows
// only the clock for today's messages; a weekday or a date means an older
// one, and ok is false.
func ListTime(text string, now time.Time) (time.Time, bool) {
	if dayRe.MatchString(text) {
		return time.Time{}, false
	}
	m := clockRe.FindStringSubmatch(text)
	if m == nil {
		return time.Time{}, false
	}
	h, _ := strconv.Atoi(m[1])
	min, _ := strconv.Atoi(m[2])
	switch strings.ToLower(m[4]) {
	case "p":
		if h < 12 {
			h += 12
		}
	case "a":
		if h == 12 {
			h = 0
		}
	}
	t := time.Date(now.Year(), now.Month(), now.Day(), h, min, 0, 0, now.Location())
	if t.After(now.Add(2 * time.Minute)) {
		return time.Time{}, false
	}
	return t, true
}

var (
	codeWord = regexp.MustCompile(`(?i)(c[oó]digo|code|passcode|verifica[cç][aã]o|verification|\bpin\b|\botp\b|token|security|seguran[cç]a)`)
	codeNum  = regexp.MustCompile(`\b(\d{3})[ -](\d{3})\b|\b(\d{4,8})\b`)
)

// ExtractCode finds the verification code in an e-mail: the 4 to 8 digit
// number closest after a word such as "code", "código" or "verification".
func ExtractCode(text string) (string, bool) {
	t := strings.Join(strings.Fields(text), " ")
	words := codeWord.FindAllStringIndex(t, -1)
	if len(words) == 0 {
		return "", false
	}
	best, bestDist := "", 1<<30
	for _, m := range codeNum.FindAllStringSubmatchIndex(t, -1) {
		var num string
		if m[2] >= 0 {
			num = t[m[2]:m[3]] + t[m[4]:m[5]]
		} else {
			num = t[m[6]:m[7]]
		}
		start := m[0]
		dist := 1 << 30
		for _, w := range words {
			switch {
			case w[1] <= start && start-w[1] <= 160:
				dist = min(dist, start-w[1])
			case w[0] >= m[1] && w[0]-m[1] <= 60:
				dist = min(dist, 2*(w[0]-m[1])+40) // a word after the number counts less
			}
		}
		if dist == 1<<30 {
			continue
		}
		if len(num) == 4 && (strings.HasPrefix(num, "19") || strings.HasPrefix(num, "20")) && dist > 30 {
			continue // a year
		}
		if dist < bestDist {
			best, bestDist = num, dist
		}
	}
	return best, best != ""
}

var alnumToken = regexp.MustCompile(`[A-Za-z0-9]+`)

// ExtractAlnumCode finds a code of exactly n letters or digits: the token
// closest after a word such as "code" or "código" that has a digit, mixes
// case after its first letter or is all capitals (so "Security" or
// "obrigado" are never taken for a code).
func ExtractAlnumCode(text string, n int) (string, bool) {
	t := strings.Join(strings.Fields(text), " ")
	words := codeWord.FindAllStringIndex(t, -1)
	if len(words) == 0 {
		return "", false
	}
	best, bestDist := "", 1<<30
	for _, m := range alnumToken.FindAllStringIndex(t, -1) {
		tok := t[m[0]:m[1]]
		if len(tok) != n || !codeLike(tok) || codeWord.MatchString(tok) {
			continue
		}
		dist := 1 << 30
		for _, w := range words {
			if w[1] <= m[0] && m[0]-w[1] <= 200 {
				dist = min(dist, m[0]-w[1])
			}
		}
		if dist < bestDist {
			best, bestDist = tok, dist
		}
	}
	return best, best != ""
}

// codeLike tells a generated code from a word.
func codeLike(tok string) bool {
	var digit, upper, lower bool
	for i, r := range tok {
		switch {
		case r >= '0' && r <= '9':
			digit = true
		case r >= 'A' && r <= 'Z':
			if i > 0 {
				upper = true
			}
		case r >= 'a' && r <= 'z':
			lower = true
		}
	}
	allUpper := strings.ToUpper(tok) == tok
	return digit || (upper && lower) || allUpper
}

var (
	scriptRe = regexp.MustCompile(`(?is)<(script|style|head)\b.*?</(script|style|head)>`)
	tagRe    = regexp.MustCompile(`(?s)<[^>]*>`)
)

// TextFromHTML turns an e-mail body into plain text.
func TextFromHTML(s string) string {
	s = scriptRe.ReplaceAllString(s, " ")
	s = tagRe.ReplaceAllString(s, " ")
	return strings.Join(strings.Fields(html.UnescapeString(s)), " ")
}

// linkRe finds the links of an e-mail body.
var linkRe = regexp.MustCompile(`(?i)href\s*=\s*["']([^"']+)["']`)

// ExtractLink returns the first link of an HTML e-mail whose URL matches
// want (a confirmation link).
func ExtractLink(body string, want *regexp.Regexp) (string, bool) {
	for _, m := range linkRe.FindAllStringSubmatch(body, -1) {
		u := html.UnescapeString(m[1])
		if want.MatchString(u) {
			return u, true
		}
	}
	return "", false
}
