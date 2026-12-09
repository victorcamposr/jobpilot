package inbox

import (
	"context"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/go-rod/rod"

	"github.com/victorcamposr/jobpilot/internal/browser"
	"github.com/victorcamposr/jobpilot/internal/guard"
	"github.com/victorcamposr/jobpilot/internal/login"
	"github.com/victorcamposr/jobpilot/internal/store"
)

// Actor opens the confirmation links of the stored e-mails (action
// confirm) in the jobpilot browser, one tab each, and keeps a screenshot.
// It types nothing and clicks at most one button: the only one on a page
// with no field, when it says confirm or verify.
type Actor struct {
	Browser login.Pages
	Store   *store.Store
	Home    string        // data dir; screenshots go to out/inbox-actions
	Max     int           // links opened per run (default 5)
	Settle  time.Duration // wait after the page loads (default 3s)
	Log     io.Writer
	// Trusted re-checks a stored link before it is opened (default
	// TrustedLink).
	Trusted func(link, address string, linked bool) bool
}

// ActSummary is what a run of the Actor did.
type ActSummary struct {
	Done, Owner, Failed int
	Left                int // over Max, left for the next run
}

func (a *Actor) logf(format string, args ...any) {
	if a.Log != nil {
		fmt.Fprintf(a.Log, format+"\n", args...)
	}
}

// Run opens the links of the e-mails received since since that wait for
// it. Each e-mail is tried once: what came of it is stored, and a failure
// is left to the owner.
func (a *Actor) Run(ctx context.Context, since time.Time) (ActSummary, error) {
	var sum ActSummary
	todo, err := a.Store.InboxToConfirm(ctx, since)
	if err != nil {
		return sum, err
	}
	max := a.Max
	if max <= 0 {
		max = 5
	}
	trusted := a.Trusted
	if trusted == nil {
		trusted = TrustedLink
	}
	for i, m := range todo {
		if i >= max {
			sum.Left = len(todo) - max
			break
		}
		if err := ctx.Err(); err != nil {
			return sum, err
		}
		var result, note, shot string
		if !trusted(m.Link, m.Address, m.JobID > 0) {
			result, note = store.ActResultOwner, "the link is not on a known site: not opened"
		} else {
			result, note, shot = a.open(ctx, m)
		}
		switch result {
		case store.ActResultDone:
			sum.Done++
		case store.ActResultOwner:
			sum.Owner++
		default:
			sum.Failed++
		}
		a.logf("inbox act: #%d %s: %s: %s", m.ID, hostOf(m.Link), result, note)
		if err := a.Store.SetInboxActed(ctx, m.ID, result, cut(note, 400), shot); err != nil {
			return sum, err
		}
	}
	return sum, nil
}

// open loads the link, waits, and keeps a screenshot (path relative to
// Home).
func (a *Actor) open(ctx context.Context, m store.InboxMessage) (result, note, shot string) {
	page, err := a.Browser.NewPage()
	if err != nil {
		return store.ActResultFailed, "new tab: " + err.Error(), ""
	}
	defer page.Close()
	p := page.Context(ctx).Timeout(60 * time.Second)
	if err := p.Navigate(m.Link); err != nil {
		return store.ActResultFailed, "open: " + err.Error(), ""
	}
	_ = p.WaitLoad()
	a.settle(ctx)
	notes := []string{"opened " + hostOf(m.Link)}
	if info, err := p.Info(); err == nil && hostOf(info.URL) != hostOf(m.Link) {
		notes = append(notes, "ended on "+hostOf(info.URL))
	}
	shot = filepath.Join("out", "inbox-actions", fmt.Sprintf("%s-%d.png", time.Now().Format("2006-01-02"), m.ID))
	if err := a.screenshot(p, shot); err != nil {
		notes = append(notes, err.Error())
		shot = ""
	}
	if ch, _ := browser.Challenge(p, false); ch != nil {
		notes = append(notes, "the page shows a challenge ("+ch.Reason+")")
		return store.ActResultOwner, strings.Join(notes, "; "), shot
	}
	s, err := scanPage(p)
	if err != nil {
		notes = append(notes, "read the page: "+err.Error())
		return store.ActResultOwner, strings.Join(notes, "; "), shot
	}
	if confirmClick(s) {
		if clicked, err := clickConfirm(p); err != nil || !clicked {
			notes = append(notes, fmt.Sprintf("the %q button could not be clicked", s.Buttons[0]))
			return store.ActResultOwner, strings.Join(notes, "; "), shot
		}
		notes = append(notes, fmt.Sprintf("clicked %q", s.Buttons[0]))
		_ = p.WaitLoad()
		a.settle(ctx)
		after := strings.TrimSuffix(shot, ".png") + "-after.png"
		if shot == "" {
			after = ""
		}
		if after != "" && a.screenshot(p, after) == nil {
			shot = after
		}
		if s2, err := scanPage(p); err == nil {
			s = s2
		}
	}
	result, why := pageOutcome(s)
	if why != "" {
		notes = append(notes, why)
	}
	return result, strings.Join(notes, "; "), shot
}

func (a *Actor) settle(ctx context.Context) {
	d := a.Settle
	if d == 0 {
		d = 3 * time.Second
	}
	_ = guard.Sleep(ctx, d)
}

func (a *Actor) screenshot(p *rod.Page, rel string) error {
	path := filepath.Join(a.Home, rel)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	png, err := p.Screenshot(true, nil)
	if err != nil {
		return fmt.Errorf("screenshot: %w", err)
	}
	return os.WriteFile(path, png, 0o600)
}

// pageScan is what a confirmation page shows.
type pageScan struct {
	Fields  int      `json:"fields"`  // visible inputs, text areas and selects (not buttons)
	Buttons []string `json:"buttons"` // texts of the visible buttons
	Text    string   `json:"text"`    // start of the page text
}

// scanJS counts the visible fields and buttons and marks the button when
// it is the only one.
const scanJS = `() => {
	const vis = el => {
		const r = el.getBoundingClientRect(), s = getComputedStyle(el);
		return r.width > 0 && r.height > 0 && s.visibility !== 'hidden' && s.display !== 'none';
	};
	const fields = Array.from(document.querySelectorAll('input, textarea, select')).filter(el => {
		const t = (el.getAttribute('type') || '').toLowerCase();
		return vis(el) && !['hidden', 'submit', 'button', 'image', 'reset'].includes(t);
	});
	const buttons = Array.from(document.querySelectorAll('button, input[type=submit], input[type=button], [role=button]')).filter(vis);
	document.querySelectorAll('[data-jobpilot-confirm]').forEach(e => e.removeAttribute('data-jobpilot-confirm'));
	if (buttons.length === 1) buttons[0].setAttribute('data-jobpilot-confirm', '1');
	return {
		fields: fields.length,
		buttons: buttons.map(b => (b.innerText || b.value || b.getAttribute('aria-label') || '').trim().slice(0, 80)),
		text: (document.body ? document.body.innerText : '').slice(0, 4000),
	};
}`

func scanPage(p *rod.Page) (pageScan, error) {
	var s pageScan
	res, err := p.Timeout(10 * time.Second).Eval(scanJS)
	if err != nil {
		return s, err
	}
	err = res.Value.Unmarshal(&s)
	return s, err
}

func clickConfirm(p *rod.Page) (bool, error) {
	res, err := p.Timeout(10 * time.Second).Eval(`() => {
		const e = document.querySelector('[data-jobpilot-confirm]');
		if (!e) return false;
		e.click();
		return true;
	}`)
	if err != nil {
		return false, err
	}
	return res.Value.Bool(), nil
}

var (
	// confirmButtonRe is a button that only confirms.
	confirmButtonRe = re(`^(confirm|confirmar|confirme|verify|verificar|verifique|validar|validate|ativar|activate|activar)\b.{0,30}$`)
	// confirmedRe says the confirmation went through.
	confirmedRe = re(`\b(verified|confirmed|activated|verificad[oa]|confirmad[oa]|ativad[oa]|activad[oa]|validad[oa]|` +
		`success|sucesso|exito|thank you for confirming|obrigad[oa] por confirmar|gracias por confirmar)`)
	// expiredRe says the link no longer works.
	expiredRe = re(`\b(expired|expirou|expirado|expirad[oa]|invalid (link|token)|link invalido|token invalido|enlace invalido|` +
		`no longer valid|nao e mais valido|ya no es valido|page not found|pagina nao encontrada|404)\b`)
)

// confirmClick tells whether the page shows one button that confirms and
// nothing else to fill: the only case where jobpilot clicks.
func confirmClick(s pageScan) bool {
	return s.Fields == 0 && len(s.Buttons) == 1 && confirmButtonRe.MatchString(fold(s.Buttons[0]))
}

// pageOutcome reads the page after the link (and the click).
func pageOutcome(s pageScan) (result, why string) {
	text := fold(s.Text)
	switch {
	case expiredRe.MatchString(text):
		return store.ActResultOwner, "the page says the link expired or is invalid"
	case confirmedRe.MatchString(text):
		return store.ActResultDone, "the page says it is confirmed"
	case s.Fields > 0:
		return store.ActResultOwner, "the page asks for more (a form or a sign-in)"
	}
	for _, b := range s.Buttons {
		if verifyLinkRe.MatchString(fold(b)) {
			return store.ActResultOwner, fmt.Sprintf("the page waits for a click on %q", b)
		}
	}
	return store.ActResultDone, ""
}

func hostOf(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return u.Hostname()
}
