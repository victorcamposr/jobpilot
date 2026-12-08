package inbox

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/go-rod/rod"

	"github.com/victorcamposr/jobpilot/internal/guard"
	"github.com/victorcamposr/jobpilot/internal/login"
)

// Folders of Outlook web read by default: the inbox (both tabs when the
// Focused inbox is on) and junk, where replies of unknown senders land.
var Folders = []Folder{
	{Name: "inbox", URL: login.OutlookURL},
	{Name: "junk", URL: "https://outlook.live.com/mail/0/junkemail"},
}

// Folder is one mail folder and its address in Outlook web.
type Folder struct {
	Name string
	URL  string
}

// Reader reads the recent messages of Outlook web in the jobpilot browser.
// Only the messages Want accepts (judged by the list preview) are opened;
// opening one marks it read, so a message that was unread is marked
// unread again right after.
type Reader struct {
	Browser login.Pages
	Account string // when set, the page must show it
	Since   time.Time
	Folders []Folder // default Folders
	Want    func(Message) bool
	Max     int // list rows looked at per folder (default 1500)
	Log     io.Writer
	Now     func() time.Time
}

// Stats counts what the reader did.
type Stats struct {
	Listed         int // rows in the date window
	Opened         int
	Restored       int // opened unread messages marked unread again
	RestoreFailed  int // unread messages left read
	OldestReached  bool
	FoldersRead    []string
	FolderFailures []string
}

// ErrSignedOut is returned when Outlook web is not signed in.
var ErrSignedOut = login.ErrMailSignedOut

func (r *Reader) logf(format string, args ...any) {
	if r.Log != nil {
		fmt.Fprintf(r.Log, format+"\n", args...)
	}
}

func (r *Reader) now() time.Time {
	if r.Now != nil {
		return r.Now()
	}
	return time.Now()
}

// Read returns the messages received since r.Since, newest first per folder.
func (r *Reader) Read(ctx context.Context) ([]Message, Stats, error) {
	var st Stats
	folders := r.Folders
	if folders == nil {
		folders = Folders
	}
	page, err := r.Browser.NewPage()
	if err != nil {
		return nil, st, err
	}
	defer page.Close()
	page = page.Context(ctx)
	var out []Message
	for i, f := range folders {
		msgs, err := r.readFolder(ctx, page, f, i == 0, &st)
		if err != nil {
			if i == 0 || errors.Is(err, ErrSignedOut) || ctx.Err() != nil {
				return out, st, err
			}
			st.FolderFailures = append(st.FolderFailures, f.Name+": "+err.Error())
			continue
		}
		out = append(out, msgs...)
	}
	return out, st, nil
}

func (r *Reader) readFolder(ctx context.Context, page *rod.Page, f Folder, first bool, st *Stats) ([]Message, error) {
	if err := page.Navigate(f.URL); err != nil {
		return nil, err
	}
	_ = page.Timeout(30 * time.Second).WaitLoad()
	if err := r.waitList(ctx, page); err != nil {
		info, ierr := page.Info()
		if ierr == nil && !strings.Contains(info.URL, "outlook.live.com/mail") {
			return nil, ErrSignedOut
		}
		return nil, err
	}
	if first && r.Account != "" && !login.AccountShown(ctx, page, r.Account) {
		return nil, login.ErrWrongMailbox
	}
	msgs, err := r.readList(ctx, page, f.Name, st)
	if err != nil {
		return msgs, err
	}
	st.FoldersRead = append(st.FoldersRead, f.Name)
	// The Focused inbox splits the list in two tabs.
	if ok, _ := evalBool(page, clickOtherJS); ok {
		_ = guard.Sleep(ctx, 3*time.Second)
		more, err := r.readList(ctx, page, f.Name+"/other", st)
		msgs = append(msgs, more...)
		if err != nil {
			return msgs, err
		}
		st.FoldersRead = append(st.FoldersRead, f.Name+"/other")
	}
	return msgs, nil
}

// waitList waits up to 40 s for the message list (an empty folder shows
// no row, so a listbox alone is enough).
func (r *Reader) waitList(ctx context.Context, page *rod.Page) error {
	for i := 0; i < 40; i++ {
		if ok, _ := evalBool(page, `() => !!document.querySelector('[role="listbox"]')`); ok {
			_ = guard.Sleep(ctx, 2*time.Second)
			return nil
		}
		if err := guard.Sleep(ctx, time.Second); err != nil {
			return err
		}
	}
	return errors.New("the message list did not show")
}

func evalBool(page *rod.Page, js string, args ...any) (bool, error) {
	res, err := page.Timeout(10*time.Second).Eval(js, args...)
	if err != nil {
		return false, err
	}
	return res.Value.Bool(), nil
}

const clickOtherJS = `() => {
  const tabs = [...document.querySelectorAll('[role="tab"], button')];
  const t = tabs.find(e => /^(outros|other)$/i.test((e.innerText || '').trim()));
  if (!t || t.getAttribute('aria-selected') === 'true') return false;
  t.click();
  return true;
}`

// row is one line of the message list.
type row struct {
	Key    string   `json:"key"`
	Label  string   `json:"label"`
	Text   string   `json:"text"`
	Titles []string `json:"titles"`
}

const rowsJS = `() => JSON.stringify([...document.querySelectorAll('[role="listbox"] [role="option"]')].map(el => ({
  key: el.getAttribute('data-convid') || el.id || '',
  label: el.getAttribute('aria-label') || '',
  text: el.innerText || '',
  titles: [...el.querySelectorAll('[title]')].map(x => x.getAttribute('title') || '').slice(0, 12),
})))`

// scrollJS scrolls the list: Outlook scrolls a box inside the listbox
// (class customScrollBar), older layouts one of its parents.
const scrollJS = `() => {
  const lb = document.querySelector('[role="listbox"]');
  if (!lb) return false;
  const scrolls = e => e.scrollHeight > e.clientHeight + 5 && /(auto|scroll)/.test(getComputedStyle(e).overflowY);
  const all = [...lb.querySelectorAll('div')].filter(scrolls);
  for (let p = lb; p; p = p.parentElement) if (scrolls(p)) all.push(p);
  if (!all.length) return false;
  // The list box is the tallest one (a row may scroll a box of its own).
  const el = all.reduce((a, b) => b.scrollHeight > a.scrollHeight ? b : a);
  const before = el.scrollTop;
  el.scrollTop = before + Math.max(200, el.clientHeight * 0.8);
  return el.scrollTop > before;
}`

// readList walks the list down to r.Since and opens the wanted rows.
func (r *Reader) readList(ctx context.Context, page *rod.Page, folder string, st *Stats) ([]Message, error) {
	max := r.Max
	if max <= 0 {
		max = 1500
	}
	seen := map[string]bool{}
	var out []Message
	stuck, listed := 0, st.Listed
	reason := "row limit"
	defer func() {
		r.logf("inbox: %s: %d rows looked at, %d in the window, stopped at %s", folder, len(seen), st.Listed-listed, reason)
	}()
	for len(seen) < max {
		res, err := page.Timeout(15 * time.Second).Eval(rowsJS)
		if err != nil {
			return out, err
		}
		var rows []row
		if err := json.Unmarshal([]byte(res.Value.Str()), &rows); err != nil {
			return out, err
		}
		fresh, older := 0, 0
		for _, rw := range rows {
			if rw.Key == "" || seen[rw.Key] {
				continue
			}
			seen[rw.Key] = true
			fresh++
			m, ok := parseRow(rw, r.now())
			if !ok {
				continue
			}
			m.Folder = folder
			if m.At.Before(r.Since) {
				older++
				continue
			}
			st.Listed++
			if r.Want != nil && r.Want(m) {
				m = r.open(ctx, page, rw, m, st)
			}
			out = append(out, m)
		}
		// The list is newest first (pinned rows aside): once the rows at
		// the bottom are older than the window, the rest is too.
		if len(rows) > 0 {
			if last, ok := parseRow(rows[len(rows)-1], r.now()); ok && last.At.Before(r.Since) && older > 0 {
				st.OldestReached = true
				reason = "the start of the window"
				break
			}
		}
		moved, _ := evalBool(page, scrollJS)
		if !moved && fresh == 0 {
			stuck++
		} else {
			stuck = 0
		}
		if stuck >= 3 {
			reason = "the end of the list"
			break
		}
		if err := guard.Sleep(ctx, 1200*time.Millisecond); err != nil {
			return out, err
		}
	}
	return out, nil
}

var (
	emailRe = regexp.MustCompile(`^[^\s@]+@[^\s@]+\.[a-zA-Z]{2,}$`)
	// listDateRe reads the date title of a row: "Ter, 08/12/2026 17:27"
	// (pt) or "Tue 12/8/2026 5:27 PM" (en).
	listDateRe = regexp.MustCompile(`(?i)^\s*([\p{L}.]+),?\s+(\d{1,2})/(\d{1,2})/(\d{4})\s+(\d{1,2}):(\d{2})(\s*([ap])\.?\s?m\.?)?\s*$`)
	unreadRe   = regexp.MustCompile(`(?i)^(n[aã]o lid[oa]s?|unread)\b`)
	markReadRe = regexp.MustCompile(`(?i)^(marcar como lid[oa]|mark as read)$`)
	ptDays     = regexp.MustCompile(`(?i)^(seg|ter|qua|qui|sex|s[aá]b|dom)`)
)

// ParseListDate reads the date title of a list row in local time.
func ParseListDate(s string, loc *time.Location) (time.Time, bool) {
	m := listDateRe.FindStringSubmatch(s)
	if m == nil {
		return time.Time{}, false
	}
	a, _ := strconv.Atoi(m[2])
	b, _ := strconv.Atoi(m[3])
	year, _ := strconv.Atoi(m[4])
	h, _ := strconv.Atoi(m[5])
	min, _ := strconv.Atoi(m[6])
	day, month := a, b // pt: day/month
	if m[8] != "" || !ptDays.MatchString(m[1]) {
		day, month = b, a // en: month/day
	}
	switch strings.ToLower(m[8]) {
	case "p":
		if h < 12 {
			h += 12
		}
	case "a":
		if h == 12 {
			h = 0
		}
	}
	if month < 1 || month > 12 || day < 1 || day > 31 || h > 23 {
		return time.Time{}, false
	}
	return time.Date(year, time.Month(month), day, h, min, 0, 0, loc), true
}

// parseRow turns a list row into a message with the preview as its text.
func parseRow(rw row, now time.Time) (Message, bool) {
	var m Message
	dated := false
	for _, t := range rw.Titles {
		t = strings.TrimSpace(t)
		switch {
		case m.Address == "" && emailRe.MatchString(t):
			m.Address = strings.ToLower(t)
		case !dated:
			if at, ok := ParseListDate(t, now.Location()); ok {
				m.At, dated = at, true
			}
		}
		if markReadRe.MatchString(t) {
			m.Unread = true
		}
	}
	if unreadRe.MatchString(rw.Label) {
		m.Unread = true
	}
	if !dated {
		at, ok := login.ListTime(rw.Text, now)
		if !ok {
			return m, false
		}
		m.At = at
	}
	var lines []string
	for _, l := range strings.Split(rw.Text, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			lines = append(lines, l)
		}
	}
	if len(lines) > 0 {
		m.Sender = lines[0]
	}
	if len(lines) > 1 {
		m.Subject = lines[1]
	}
	if len(lines) > 2 {
		m.Text = strings.Join(lines[2:], "\n")
	}
	return m, true
}

const openJS = `(key) => {
  const el = [...document.querySelectorAll('[role="listbox"] [role="option"]')].find(e => (e.getAttribute('data-convid') || e.id) === key);
  if (!el) return false;
  el.scrollIntoView({block: 'center'});
  el.click();
  return true;
}`

// paneJS reads the reading pane once it shows the subject.
const paneJS = `(subject) => {
  const bodies = [...document.querySelectorAll('[aria-label="Corpo da mensagem"], [aria-label="Message body"]')];
  if (!bodies.length) return '';
  const main = document.querySelector('[role="main"]') || document.body;
  const want = subject.slice(0, 40).toLowerCase();
  if (want && !(main.innerText || '').toLowerCase().includes(want)) return '';
  const links = [];
  for (const b of bodies) for (const a of b.querySelectorAll('a[href]')) {
    links.push({text: (a.innerText || a.getAttribute('aria-label') || '').trim().slice(0, 120), url: a.href});
  }
  const head = (main.innerText || '').slice(0, 400);
  return JSON.stringify({text: bodies.map(b => b.innerText || '').join('\n\n'), links, head});
}`

// unreadJS marks a row unread again; it returns the state of the row's
// read toggle afterwards ("unread", "read" or "").
const unreadJS = `(key, click) => {
  const el = [...document.querySelectorAll('[role="listbox"] [role="option"]')].find(e => (e.getAttribute('data-convid') || e.id) === key);
  if (!el) return '';
  const toggles = [...el.querySelectorAll('[title]')];
  const toUnread = toggles.find(x => /^(marcar como n[aã]o lid[oa]|mark as unread)$/i.test(x.getAttribute('title') || ''));
  const toRead = toggles.find(x => /^(marcar como lid[oa]|mark as read)$/i.test(x.getAttribute('title') || ''));
  if (toUnread && click) { toUnread.click(); return 'clicked'; }
  return toRead ? 'unread' : (toUnread ? 'read' : '');
}`

// open shows a message in the reading pane and reads its body and links.
// The preview stays the text when the body cannot be read.
func (r *Reader) open(ctx context.Context, page *rod.Page, rw row, m Message, st *Stats) Message {
	if ok, _ := evalBool(page, openJS, rw.Key); !ok {
		return m
	}
	st.Opened++
	var pane struct {
		Text  string `json:"text"`
		Links []Link `json:"links"`
		Head  string `json:"head"`
	}
	for i := 0; i < 16; i++ {
		_ = guard.Sleep(ctx, 500*time.Millisecond)
		res, err := page.Timeout(10*time.Second).Eval(paneJS, m.Subject)
		if err != nil || res.Value.Str() == "" {
			continue
		}
		if json.Unmarshal([]byte(res.Value.Str()), &pane) == nil && strings.TrimSpace(pane.Text) != "" {
			break
		}
	}
	if strings.TrimSpace(pane.Text) != "" {
		fillFromHead(&m, pane.Head)
		m.Text = cut(strings.TrimSpace(pane.Text), 12000)
		m.Links = nil
		seen := map[string]bool{}
		for _, l := range pane.Links {
			l.URL = Unwrap(l.URL)
			l.Text = strings.Join(strings.Fields(l.Text), " ")
			if l.URL == "" || seen[l.URL+"\x00"+l.Text] {
				continue
			}
			seen[l.URL+"\x00"+l.Text] = true
			m.Links = append(m.Links, l)
		}
	}
	if m.Unread {
		r.restoreUnread(ctx, page, rw.Key, st)
	}
	// In a narrow window the message takes the list's place; close it, or
	// the list no longer scrolls.
	if ok, _ := evalBool(page, closeJS); ok {
		_ = guard.Sleep(ctx, 800*time.Millisecond)
	}
	return m
}

const closeJS = `() => {
  const b = [...document.querySelectorAll('[title], [aria-label]')].find(e =>
    /^(fechar|close)$/i.test((e.getAttribute('title') || e.getAttribute('aria-label') || '').trim()) && e.offsetParent !== null);
  if (b) { b.click(); return true; }
  document.dispatchEvent(new KeyboardEvent('keydown', {key: 'Escape', bubbles: true}));
  return false;
}`

var fromLineRe = regexp.MustCompile(`^(.*?)\s*<([^<>\s]+@[^<>\s]+)>$`)

// fillFromHead takes the subject and sender from the top of the reading
// pane when the list row did not show them.
func fillFromHead(m *Message, head string) {
	var lines []string
	for _, l := range strings.Split(head, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			lines = append(lines, l)
		}
	}
	if len(lines) == 0 {
		return
	}
	if m.Subject == "" {
		m.Subject = lines[0]
	}
	for _, l := range lines[1:min(len(lines), 6)] {
		if mm := fromLineRe.FindStringSubmatch(l); mm != nil {
			if m.Sender == "" || strings.EqualFold(m.Sender, m.Address) {
				if name := strings.TrimSpace(mm[1]); name != "" {
					m.Sender = name
				}
			}
			if m.Address == "" {
				m.Address = strings.ToLower(mm[2])
			}
			break
		}
	}
}

// restoreUnread marks a just opened message unread again.
func (r *Reader) restoreUnread(ctx context.Context, page *rod.Page, key string, st *Stats) {
	// Outlook marks the message read a moment after it shows.
	_ = guard.Sleep(ctx, time.Second)
	for i := 0; i < 3; i++ {
		res, err := page.Timeout(10*time.Second).Eval(unreadJS, key, true)
		if err == nil && res.Value.Str() == "unread" {
			st.Restored++
			return
		}
		_ = guard.Sleep(ctx, 800*time.Millisecond)
		res, err = page.Timeout(10*time.Second).Eval(unreadJS, key, false)
		if err == nil && res.Value.Str() == "unread" {
			st.Restored++
			return
		}
	}
	st.RestoreFailed++
	r.logf("inbox: could not mark a message unread again (%s)", key)
}

// Unwrap returns the address behind an Outlook safe link.
func Unwrap(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	if strings.HasSuffix(u.Hostname(), "safelinks.protection.outlook.com") {
		if t := u.Query().Get("url"); t != "" {
			return t
		}
	}
	return raw
}
