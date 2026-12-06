// Package login signs the jobpilot browser in to the job sites with the
// credentials kept in internal/secret.
//
// Each site is a small description (one file per site): where to check the
// session, how to tell it is signed in, which buttons reveal the sign-in form
// and who sends its verification e-mails. One engine runs every site: it
// fills the user and the password with human pacing, accepts "stay signed in"
// prompts and, when a site sends a verification code by e-mail, reads it from
// Outlook web in the same browser.
//
// A captcha, a "verify you are human" puzzle, an SMS or app approval stops the
// site: the platform is paused through the guard and the result says
// needs_owner, with a screenshot. There is no captcha solving and no evasion.
// A password is typed once: a site that refuses it is not tried again.
package login

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/input"

	"github.com/victorcamposr/jobpilot/internal/apply"
	"github.com/victorcamposr/jobpilot/internal/guard"
	"github.com/victorcamposr/jobpilot/internal/secret"
)

// Status of one sign-in.
type Status string

const (
	StatusAlready        Status = "already_signed_in"
	StatusSignedIn       Status = "signed_in"
	StatusNoCredentials  Status = "no_credentials"
	StatusNoAccount      Status = "no_account"
	StatusBadCredentials Status = "bad_credentials"
	StatusNeedsOwner     Status = "needs_owner"
	StatusPaused         Status = "paused"
	StatusFailed         Status = "failed"
)

// Result of one site.
type Result struct {
	Site       string `json:"site"`
	Status     Status `json:"status"`
	Detail     string `json:"detail"`
	Screenshot string `json:"screenshot,omitempty"`
}

// Site describes one job site.
type Site struct {
	Name string
	// Check is a page that only a signed-in user sees; In matches the
	// final URL of a signed-in visit.
	Check string
	In    *regexp.Regexp
	// OutText matches the top of a signed-out page that keeps the Check
	// URL (Gupy shows its public home there).
	OutText *regexp.Regexp
	// Login is the sign-in page; empty means wherever Check redirects.
	Login string
	// Reveal are button texts that lead to the sign-in form (an "Entrar"
	// link, "continue with e-mail"), clicked when no field is visible.
	Reveal *regexp.Regexp
	// MailFrom matches the sender of the site's verification e-mails.
	MailFrom *regexp.Regexp
	// NoAccount and BadPassword match the site's own error messages, on
	// top of the common ones.
	NoAccount, BadPassword *regexp.Regexp
}

// Common wording of the sign-in pages.
var (
	// submitText are the buttons that send a sign-in step.
	submitText = regexp.MustCompile(`(?i)^(entrar|sign in|log in|login|acessar|continuar|continue|next|pr[oó]ximo|avan[cç]ar|seguinte|submit|enviar|verificar|verify|confirmar|confirm|fazer login|iniciar sess[aã]o)$`)
	// revealText are the buttons that lead to the sign-in form.
	revealText = regexp.MustCompile(`(?i)^(entrar|sign in|log in|login|acessar|j[aá] tenho (uma )?conta|entrar com (e-?mail|email e senha)|continuar com e-?mail|continue with e-?mail|sign in with e-?mail|use e-?mail|usar e-?mail|sou candidato|para candidatos|candidato)$`)
	// passwordWay picks the password over a code or an app approval when
	// the site offers both.
	passwordWay    = regexp.MustCompile(`(?i)^(use (your|a) password|usar (sua|a) senha|use password|sign in with (a )?password( instead)?|entrar com (a )?senha|fazer login com senha|log in with password|usar senha)`)
	staySignedText = regexp.MustCompile(`(?i)(stay signed in|keep me signed in|continuar conectado|manter (me )?conectado|permanecer conectado|remember (me|this device)|lembrar (de mim|este dispositivo))`)
	staySignedYes  = regexp.MustCompile(`(?i)^(yes|sim|continue|continuar|ok)$`)
	// skipText dismisses optional prompts after the sign-in (passkeys,
	// app ads, "secure your account").
	skipText   = regexp.MustCompile(`(?i)^(skip( for now)?|ignorar( por enquanto)?|agora n[aã]o|not now|maybe later|talvez mais tarde|pular|lembrar mais tarde|remind me later|cancel|cancelar|fechar|close)$`)
	codePrompt = regexp.MustCompile(`(?i)(verification code|c[oó]digo de (verifica[cç][aã]o|seguran[cç]a|acesso|confirma[cç][aã]o)|enter (the )?code|digite o c[oó]digo|insira o c[oó]digo|we sent (a|the) code|enviamos (um|o) c[oó]digo|one-time (code|passcode)|c[oó]digo [uú]nico|6-digit|6 d[ií]gitos)`)
	// smsOrApp is a second factor that cannot be read from the mailbox.
	smsOrApp        = regexp.MustCompile(`(?i)(text message|sms|celular|phone number ending|telefone terminado|authenticator|autenticador|approve (the )?(sign-?in|request)|aprove a (solicita[cç][aã]o|entrada)|open the (linkedin )?app|abra o app|tap yes|toque em sim|check your (phone|linkedin app)|verifique seu (telefone|celular|app))`)
	noAccountText   = regexp.MustCompile(`(?i)(account (doesn'?t|does not) exist|that microsoft account doesn'?t exist|couldn'?t find (an|your) account|no account (found|with)|not registered|n[aã]o (encontramos|existe) (uma |nenhuma )?conta|conta n[aã]o (encontrada|existe)|e-?mail n[aã]o (cadastrado|encontrado)|usu[aá]rio n[aã]o (encontrado|cadastrado)|n[aã]o h[aá] (uma )?conta)`)
	badPasswordText = regexp.MustCompile(`(?i)((password|senha) (is )?(incorrect|wrong|inv[aá]lida|incorreta|errada)|incorrect password|wrong password|(e-?mail|usu[aá]rio|login) (e|ou|and|or) senha (inv[aá]lid|incorret)|invalid (email|e-mail|username|login) or password|invalid credentials|credenciais inv[aá]lidas|dados (de acesso )?(inv[aá]lidos|incorretos)|your account or password is incorrect|sua conta ou senha est[aá] incorreta|that'?s not the right password|hmm, that'?s not the right password|senha n[aã]o confere)`)
)

// Pages opens browser tabs.
type Pages interface {
	NewPage() (*rod.Page, error)
}

// Env is what a sign-in run needs.
type Env struct {
	Browser Pages
	Secrets secret.Store
	Guard   *guard.Guard // nil: no pause check or trip
	Pacer   *guard.Pacer
	// ShotDir receives <site>.png when a site needs the owner or fails.
	ShotDir string
	// Mail reads verification codes; nil disables the e-mail step.
	Mail *Mailbox
	// Timeout bounds one site (default 3 minutes).
	Timeout time.Duration
	Now     func() time.Time
	// Log receives one line per step (optional; never a password).
	Log func(format string, args ...any)
}

func (e *Env) now() time.Time {
	if e.Now != nil {
		return e.Now()
	}
	return time.Now()
}

func (e *Env) logf(format string, args ...any) {
	if e.Log != nil {
		e.Log(format, args...)
	}
}

// Run signs in to one site.
func Run(ctx context.Context, env *Env, s Site) Result {
	res := Result{Site: s.Name}
	if env.Guard != nil {
		if err := env.Guard.Allow(ctx, s.Name); err != nil && errors.Is(err, guard.ErrPaused) {
			res.Status, res.Detail = StatusPaused, err.Error()
			return res
		}
	}
	cred, err := env.Secrets.Get(s.Name)
	if err != nil {
		if errors.Is(err, secret.ErrNotFound) {
			res.Status, res.Detail = StatusNoCredentials, "jobpilot secret set "+s.Name+" --user <login>"
			return res
		}
		res.Status, res.Detail = StatusFailed, err.Error()
		return res
	}
	page, err := env.Browser.NewPage()
	if err != nil {
		res.Status, res.Detail = StatusFailed, err.Error()
		return res
	}
	defer page.Close()
	timeout := env.Timeout
	if timeout == 0 {
		timeout = 3 * time.Minute
	}
	rctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	r := &run{env: env, site: s, cred: cred, page: page.Context(rctx), ctx: rctx, started: env.now()}
	res = r.do()
	res.Site = s.Name
	if res.Status == StatusNeedsOwner || res.Status == StatusFailed || res.Status == StatusBadCredentials || res.Status == StatusNoAccount {
		res.Screenshot = r.shot()
	}
	if res.Status == StatusNeedsOwner && env.Guard != nil {
		if until, err := env.Guard.Trip(context.WithoutCancel(ctx), s.Name, guard.Challenge{Kind: "login", Reason: res.Detail}); err == nil {
			res.Detail += "; paused until " + until.Format("2006-01-02 15:04")
		}
	}
	return res
}

type run struct {
	env     *Env
	site    Site
	cred    secret.Credential
	page    *rod.Page
	ctx     context.Context
	started time.Time

	typedUser, typedPass, typedCode bool
	reveals, stays, skips, ways     int
	lastURL                         string
}

// form is what page.js found.
type form struct {
	Email         bool     `json:"email"`
	EmailValue    string   `json:"emailValue"`
	Password      bool     `json:"password"`
	PasswordValue bool     `json:"passwordValue"`
	Code          bool     `json:"code"`
	CodeBoxes     int      `json:"codeBoxes"`
	Buttons       []button `json:"buttons"`
}

type button struct {
	ID     string `json:"id"`
	Text   string `json:"text"`
	Submit bool   `json:"submit"`
}

//go:embed page.js
var pageJS string

func (r *run) do() Result {
	if err := r.open(r.site.Check); err != nil {
		return Result{Status: StatusFailed, Detail: "open " + r.site.Check + ": " + err.Error()}
	}
	snap, err := apply.Snapshot(r.page)
	if err != nil {
		return Result{Status: StatusFailed, Detail: err.Error()}
	}
	if r.signedIn(snap) {
		return Result{Status: StatusAlready, Detail: shortURL(snap.URL)}
	}
	r.env.logf("%s: signed out (%s)", r.site.Name, shortURL(snap.URL))
	if r.site.Login != "" {
		if err := r.open(r.site.Login); err != nil {
			return Result{Status: StatusFailed, Detail: "open " + r.site.Login + ": " + err.Error()}
		}
	}
	for step := 0; step < 40; step++ {
		if err := r.ctx.Err(); err != nil {
			return Result{Status: StatusFailed, Detail: "timed out on " + shortURL(r.lastURL)}
		}
		snap, err := apply.Snapshot(r.page)
		if err != nil {
			_ = guard.Sleep(r.ctx, time.Second) // the page is navigating
			continue
		}
		r.lastURL = snap.URL
		f, err := r.discover()
		if err != nil {
			_ = guard.Sleep(r.ctx, time.Second)
			continue
		}
		res, done := r.step(snap, f)
		if done {
			return res
		}
		_ = r.page.Timeout(10*time.Second).WaitDOMStable(time.Second, 0)
		_ = guard.Sleep(r.ctx, 1500*time.Millisecond)
	}
	return Result{Status: StatusFailed, Detail: "no progress on " + shortURL(r.lastURL)}
}

// step looks at the page once and acts. done is true with the final result.
func (r *run) step(snap guard.Snapshot, f form) (Result, bool) {
	head := firstN(snap.Text, 4000)
	// Errors after our own submit first: they decide the run.
	if r.typedUser || r.typedPass {
		if m := matchAny(head, noAccountText, r.site.NoAccount); m != "" {
			return Result{Status: StatusNoAccount, Detail: "site says " + strings.ToLower(m)}, true
		}
		if r.typedPass {
			if m := matchAny(head, badPasswordText, r.site.BadPassword); m != "" {
				return Result{Status: StatusBadCredentials, Detail: "site says " + strings.ToLower(m) + " (not retried)"}, true
			}
		}
	}
	// A code sent by e-mail is the only verification jobpilot answers.
	if f.Code && !r.typedCode && (codePrompt.MatchString(head) || f.CodeBoxes > 0 || r.typedPass || r.typedUser) {
		if smsOrApp.MatchString(head) && !strings.Contains(strings.ToLower(head), "e-mail") && !strings.Contains(strings.ToLower(head), "email") {
			return Result{Status: StatusNeedsOwner, Detail: "asks for a code sent by SMS or an app"}, true
		}
		return r.code(f)
	}
	if c, ok := guard.DetectChallenge(snap); ok {
		return Result{Status: StatusNeedsOwner, Detail: c.Kind + ": " + c.Reason}, true
	}
	if r.typedPass && !f.Password && !f.Email && smsOrApp.MatchString(head) && !r.loginPage(snap) {
		return Result{Status: StatusNeedsOwner, Detail: "asks for an SMS code or an app approval"}, true
	}
	if staySignedText.MatchString(head) && r.stays < 2 {
		if b, ok := pickButton(f.Buttons, staySignedYes); ok {
			r.stays++
			r.env.logf("%s: stay signed in", r.site.Name)
			r.click(b)
			return Result{}, false
		}
	}
	if r.typedPass && !f.Password && !f.Email && !f.Code {
		if b, ok := pickButton(f.Buttons, skipText); ok && r.skips < 3 && !r.loginPage(snap) {
			r.skips++
			r.env.logf("%s: dismiss %q", r.site.Name, b.Text)
			r.click(b)
		}
		if !r.loginPage(snap) {
			return r.verify()
		}
	}
	if r.signedIn(snap) {
		return Result{Status: StatusSignedIn, Detail: shortURL(snap.URL)}, true
	}
	switch {
	case f.Password && !r.typedPass:
		if f.Email && !r.typedUser && !strings.EqualFold(strings.TrimSpace(f.EmailValue), r.cred.User) {
			if err := r.typeInto("email", r.cred.User); err != nil {
				return Result{Status: StatusFailed, Detail: "type the user: " + err.Error()}, true
			}
			r.typedUser = true
		}
		if err := r.typeInto("password", r.cred.Password); err != nil {
			return Result{Status: StatusFailed, Detail: "type the password: " + err.Error()}, true
		}
		r.typedPass = true
		r.env.logf("%s: password sent", r.site.Name)
		r.submit(f, "password")
		return Result{}, false
	case f.Password && r.typedPass:
		// Back on the password form after sending it once: a refused
		// password whose message we did not recognise. Never type again.
		if f.PasswordValue {
			r.submit(f, "password")
			return Result{}, false
		}
		return Result{Status: StatusBadCredentials, Detail: "the password form came back after one try (not retried)"}, true
	case f.Email && !r.typedUser:
		if b, ok := pickButton(f.Buttons, passwordWay); ok && r.ways < 2 {
			r.ways++
			r.click(b)
			return Result{}, false
		}
		if err := r.typeInto("email", r.cred.User); err != nil {
			return Result{Status: StatusFailed, Detail: "type the user: " + err.Error()}, true
		}
		r.typedUser = true
		r.env.logf("%s: user sent", r.site.Name)
		r.submit(f, "email")
		return Result{}, false
	}
	// Neither field: a "use your password" link, a reveal button, or wait.
	if b, ok := pickButton(f.Buttons, passwordWay); ok && r.ways < 2 {
		r.ways++
		r.click(b)
		return Result{}, false
	}
	if !r.typedUser && r.reveals < 3 {
		re := revealText
		if r.site.Reveal != nil {
			if b, ok := pickButton(f.Buttons, r.site.Reveal); ok {
				r.reveals++
				r.env.logf("%s: open the sign-in form (%q)", r.site.Name, b.Text)
				r.click(b)
				return Result{}, false
			}
		}
		if b, ok := pickButton(f.Buttons, re); ok {
			r.reveals++
			r.env.logf("%s: open the sign-in form (%q)", r.site.Name, b.Text)
			r.click(b)
			return Result{}, false
		}
	}
	if r.typedUser && !r.typedPass && !f.Email && !f.Password && smsOrApp.MatchString(head) {
		return Result{Status: StatusNeedsOwner, Detail: "asks for an SMS code or an app approval instead of a password"}, true
	}
	return Result{}, false
}

// loginPage reports whether the page is still a sign-in page.
func (r *run) loginPage(snap guard.Snapshot) bool {
	_, wall := guard.LoginWall(snap)
	return wall
}

// verify opens the Check page again and reads the session.
func (r *run) verify() (Result, bool) {
	if err := r.open(r.site.Check); err != nil {
		return Result{Status: StatusFailed, Detail: "open " + r.site.Check + ": " + err.Error()}, true
	}
	snap, err := apply.Snapshot(r.page)
	if err != nil {
		return Result{Status: StatusFailed, Detail: err.Error()}, true
	}
	if r.signedIn(snap) {
		return Result{Status: StatusSignedIn, Detail: shortURL(snap.URL)}, true
	}
	if c, ok := guard.DetectChallenge(snap); ok {
		return Result{Status: StatusNeedsOwner, Detail: c.Kind + ": " + c.Reason}, true
	}
	return Result{Status: StatusFailed, Detail: "after the sign-in the session check ended on " + shortURL(snap.URL)}, true
}

func (r *run) signedIn(snap guard.Snapshot) bool {
	if !r.site.In.MatchString(snap.URL) {
		return false
	}
	if _, wall := guard.LoginWall(snap); wall {
		return false
	}
	if r.site.OutText != nil && r.site.OutText.MatchString(firstN(snap.Text, 1500)) {
		return false
	}
	return true
}

// code reads the verification code from the mailbox and types it.
func (r *run) code(f form) (Result, bool) {
	if r.env.Mail == nil || r.site.MailFrom == nil {
		return Result{Status: StatusNeedsOwner, Detail: "asks for an e-mail code and no mailbox is set"}, true
	}
	r.env.logf("%s: waiting for the e-mail code", r.site.Name)
	since := r.started.Add(-time.Minute)
	code, err := r.env.Mail.Code(r.ctx, r.site.MailFrom, since)
	if err != nil {
		return Result{Status: StatusNeedsOwner, Detail: "e-mail code: " + err.Error()}, true
	}
	r.typedCode = true
	if f.CodeBoxes > 0 {
		for i, ch := range code {
			if i >= f.CodeBoxes {
				break
			}
			if err := r.typeInto(fmt.Sprintf("code-%d", i), string(ch)); err != nil {
				return Result{Status: StatusFailed, Detail: "type the code: " + err.Error()}, true
			}
		}
	} else if err := r.typeInto("code", code); err != nil {
		return Result{Status: StatusFailed, Detail: "type the code: " + err.Error()}, true
	}
	r.env.logf("%s: code typed", r.site.Name)
	r.submit(f, "code")
	return Result{}, false
}

func (r *run) open(u string) error {
	if err := r.page.Navigate(u); err != nil {
		return err
	}
	_ = r.page.Timeout(30 * time.Second).WaitLoad()
	_ = r.page.Timeout(8*time.Second).WaitDOMStable(time.Second, 0)
	return guard.Sleep(r.ctx, 1500*time.Millisecond)
}

func (r *run) discover() (form, error) {
	var f form
	res, err := r.page.Timeout(10 * time.Second).Eval(pageJS)
	if err != nil {
		return f, err
	}
	err = json.Unmarshal([]byte(res.Value.JSON("", "")), &f)
	return f, err
}

func (r *run) el(tag string) (*rod.Element, error) {
	return r.page.Timeout(5 * time.Second).Element(`[data-jp-login="` + tag + `"]`)
}

// typeInto types like a person into a tagged field.
func (r *run) typeInto(tag, value string) error {
	el, err := r.el(tag)
	if err != nil {
		return err
	}
	el = el.CancelTimeout()
	_ = el.ScrollIntoView()
	if err := el.Focus(); err != nil {
		return err
	}
	if err := el.SelectAllText(); err == nil {
		_ = r.page.Keyboard.Type(input.Backspace)
	}
	pacer := r.env.Pacer
	if pacer == nil {
		pacer = guard.NoPacing()
	}
	for _, ch := range value {
		if err := r.page.InsertText(string(ch)); err != nil {
			return err
		}
		if err := pacer.Keystroke(r.ctx); err != nil {
			return err
		}
	}
	return pacer.Field(r.ctx)
}

// submit sends a step: the form's own submit button when one is plain to
// see, else Enter in the field.
func (r *run) submit(f form, field string) {
	if b, ok := pickButton(f.Buttons, submitText); ok {
		if r.click(b) {
			return
		}
	}
	if el, err := r.el(field); err == nil {
		_ = el.CancelTimeout().Focus()
	}
	_ = r.page.Keyboard.Type(input.Enter)
}

func (r *run) click(b button) bool {
	el, err := r.el(b.ID)
	if err != nil {
		return false
	}
	el = el.CancelTimeout()
	_ = el.ScrollIntoView()
	if err := el.Timeout(5*time.Second).Click("left", 1); err != nil {
		_, err = el.Eval(`function() { this.click(); }`)
		return err == nil
	}
	return true
}

func (r *run) shot() string {
	if r.env.ShotDir == "" {
		return ""
	}
	if err := os.MkdirAll(r.env.ShotDir, 0o700); err != nil {
		return ""
	}
	p := filepath.Join(r.env.ShotDir, r.site.Name+".png")
	png, err := r.page.Timeout(20*time.Second).Screenshot(false, nil)
	if err != nil {
		return ""
	}
	if os.WriteFile(p, png, 0o600) != nil {
		return ""
	}
	return p
}

func pickButton(bs []button, re *regexp.Regexp) (button, bool) {
	for _, b := range bs {
		if re.MatchString(strings.TrimSpace(b.Text)) {
			return b, true
		}
	}
	return button{}, false
}

func matchAny(text string, res ...*regexp.Regexp) string {
	for _, re := range res {
		if re == nil {
			continue
		}
		if m := re.FindString(text); m != "" {
			return m
		}
	}
	return ""
}

func firstN(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

func shortURL(raw string) string {
	if i := strings.IndexAny(raw, "?#"); i >= 0 {
		raw = raw[:i]
	}
	return strings.TrimPrefix(strings.TrimPrefix(raw, "https://"), "http://")
}
