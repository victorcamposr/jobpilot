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
	// Hint, when set, returns a sign-in URL that names the user (an OAuth
	// login_hint) for the page the site sent us to; "" keeps the page.
	Hint func(pageURL, user string) string
	// ShowsAccount: a signed-in page must show the user's e-mail (Outlook
	// web may be signed in to the Windows account by single sign-on).
	ShowsAccount bool
	// NoAccount and BadPassword match the site's own error messages, on
	// top of the common ones.
	NoAccount, BadPassword *regexp.Regexp
	// SSO, when set, is a "sign in with <provider>" button preferred over
	// the site's own form, which is then never filled.
	SSO *SSO
}

// Common wording of the sign-in pages.
var (
	// submitText are the buttons that send a sign-in step.
	submitText = regexp.MustCompile(`(?i)^(entrar|sign in|log in|login|acessar|continuar|continue|next|pr[oó]ximo|avan[cç]ar|seguinte|submit|enviar|verificar|verify|confirmar|confirm|fazer login|iniciar sess[aã]o)$`)
	// revealText are the buttons that lead to the sign-in form.
	revealText = regexp.MustCompile(`(?i)^(entrar|sign in|log in|login|acessar|j[aá] tenho (uma )?conta|entrar com (e-?mail|email e senha)|continuar com e-?mail|continue with e-?mail|sign in with e-?mail|use e-?mail|usar e-?mail|sou candidato|para candidatos|candidato)$`)
	// passwordWay picks the password over a code or an app approval when
	// the site offers both.
	passwordWay = regexp.MustCompile(`(?i)^(use (your|a) password|use (sua|a) senha|usar (sua|a|minha) senha|use password|sign in with (a )?password( instead)?|entrar com (a )?senha|fazer login com senha|log in with password|usar senha)`)
	// tryLater is a site that refuses sign-ins for now (too many tries).
	tryLater = regexp.MustCompile(`(?i)(n[aã]o [eé] poss[ií]vel conect[aá]-lo no momento|we can'?t sign you in right now|try again later|tente novamente mais tarde|too many (attempts|sign-in attempts|requests)|muitas tentativas)`)
	// otherWays opens the list of sign-in methods.
	otherWays = regexp.MustCompile(`(?i)^(outras maneiras de entrar|other ways to sign in|entrar de outra forma|sign in another way|mostrar mais op[cç][oõ]es|show more options|more options|mais op[cç][oõ]es)$`)
	// passkeyText is a passkey or security key prompt: go back to the
	// other methods.
	passkeyText    = regexp.MustCompile(`(?i)(detec[cç][aã]o facial|impress[aã]o digital|chave de seguran[cç]a|face, fingerprint|fingerprint, pin|security key|passkey|chave de acesso|windows hello)`)
	backText       = regexp.MustCompile(`(?i)^(voltar|back|cancelar|cancel|←)$`)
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

// SecretName is the stored sign-in the site needs: its own, or the
// provider's when the account exists only through single sign-on.
func (s Site) SecretName() string {
	if s.SSO != nil && s.SSO.Only {
		return s.SSO.Secret
	}
	return s.Name
}

// credential returns the site's sign-in. The provider's password never
// reaches the site's own form: an SSO-only site gets an empty credential.
func (s Site) credential(st secret.Store) (secret.Credential, error) {
	c, err := st.Get(s.SecretName())
	if err != nil || s.SecretName() == s.Name {
		return c, err
	}
	return secret.Credential{}, nil
}

// Run signs in to one site, in a new tab.
func Run(ctx context.Context, env *Env, s Site) Result {
	return run1(ctx, env, s, nil)
}

// RunOn signs in to one site in a tab that is already open (an apply page
// that sent the browser to the company's own sign-in page). The tab stays
// open, on the page the sign-in ends on.
func RunOn(ctx context.Context, env *Env, s Site, page *rod.Page) Result {
	return run1(ctx, env, s, page)
}

func run1(ctx context.Context, env *Env, s Site, page *rod.Page) Result {
	res := Result{Site: s.Name}
	if env.Guard != nil {
		if err := env.Guard.Allow(ctx, s.Name); err != nil && errors.Is(err, guard.ErrPaused) {
			res.Status, res.Detail = StatusPaused, err.Error()
			return res
		}
	}
	cred, err := s.credential(env.Secrets)
	if err != nil {
		if errors.Is(err, secret.ErrNotFound) {
			res.Status, res.Detail = StatusNoCredentials, "jobpilot secret set "+s.SecretName()+" --user <login>"
			return res
		}
		res.Status, res.Detail = StatusFailed, err.Error()
		return res
	}
	if page == nil {
		p, err := env.Browser.NewPage()
		if err != nil {
			res.Status, res.Detail = StatusFailed, err.Error()
			return res
		}
		defer p.Close()
		page = p
	}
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
	switches, backs, others, stalls int
	wrongAccount, hinted            bool
	ssoClicked, backFromSSO         bool
	providerTyped                   bool
	ssoPages, ssoBack, consents     int
	ssoRetries                      int
	ssoRestarted                    bool // started again after a lost consent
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
	HumanCheck    bool     `json:"humanCheck"`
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
	if r.wrongAccount {
		return Result{Status: StatusNeedsOwner, Detail: "signed in to another account (single sign-on of the system); sign it out in the jobpilot browser (--visible)"}
	}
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
		if snap.URL != r.lastURL {
			r.env.logf("%s: on %s", r.site.Name, shortURL(snap.URL))
		}
		r.lastURL = snap.URL
		if r.site.Hint != nil && !r.hinted && !r.typedUser {
			if u := r.site.Hint(snap.URL, r.cred.User); u != "" {
				r.hinted = true
				r.env.logf("%s: open the sign-in page for the stored account", r.site.Name)
				if err := r.open(u); err != nil {
					return Result{Status: StatusFailed, Detail: err.Error()}
				}
				continue
			}
		}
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
	if r.site.SSO != nil {
		if res, done, handled := r.ssoStep(snap, f); handled {
			return res, done
		}
	}
	if m := tryLater.FindString(head); m != "" && !f.Password && !f.Email {
		return Result{Status: StatusNeedsOwner, Detail: "site says " + strings.ToLower(m)}, true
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
		// Still on a sign-in URL with nothing to fill (a chooser page the
		// site shows after the sign-in): check the session after a while.
		if r.stalls++; r.stalls >= 4 {
			return r.verify()
		}
	}
	if r.signedIn(snap) {
		return Result{Status: StatusSignedIn, Detail: shortURL(snap.URL)}, true
	}
	switch {
	case f.Password && !r.typedPass && !r.typedUser && !f.Email:
		// The site filled the account itself (single sign-on): type the
		// password only when the account on the page is ours.
		if foreign, bad := accountMismatch(head, r.cred.User); bad {
			if b, ok := pickButton(f.Buttons, regexp.MustCompile(`(?i)`+regexp.QuoteMeta(foreign)+`|^(voltar|back|←)$`)); ok && r.switches < 2 {
				r.switches++
				r.env.logf("%s: the page shows another account, going back", r.site.Name)
				r.click(b)
				return Result{}, false
			}
			return Result{Status: StatusNeedsOwner, Detail: "the page asks the password of another account (" + maskEmail(foreign) + ")"}, true
		}
		fallthrough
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
	case f.Password && r.typedPass && f.HumanCheck && f.PasswordValue:
		// The form waits for a human check (Turnstile, reCAPTCHA) before
		// it sends anything.
		if r.stalls++; r.stalls >= 3 {
			return Result{Status: StatusNeedsOwner, Detail: "a human check (captcha widget) holds the sign-in form"}, true
		}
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
	// A passkey prompt (it fails: the browser has no authenticator): back
	// to the other methods.
	if !f.Password && !f.Email && passkeyText.MatchString(firstN(head, 600)) && r.backs < 3 {
		if b, ok := pickButton(f.Buttons, passwordWay); ok && r.ways < 3 {
			r.ways++
			r.click(b)
			return Result{}, false
		}
		if b, ok := pickButton(f.Buttons, backText); ok {
			r.backs++
			r.env.logf("%s: passkey prompt, going back", r.site.Name)
			r.click(b)
			return Result{}, false
		}
	}
	// Neither field: a "use your password" link, a reveal button, or wait.
	// A page that shows another account (single sign-on) goes back to the
	// account choice first.
	if !r.typedUser {
		if foreign, bad := accountMismatch(head, r.cred.User); bad && r.switches < 2 {
			if b, ok := pickButton(f.Buttons, regexp.MustCompile(`(?i)`+regexp.QuoteMeta(foreign)+`|^(use another account|usar outra conta|trocar (de )?conta|switch account|sign in with a different account|entrar com outra conta|outra conta|voltar|back|←)$`)); ok {
				r.switches++
				r.env.logf("%s: the page shows another account, switching", r.site.Name)
				r.click(b)
				return Result{}, false
			}
		}
	}
	if b, ok := pickButton(f.Buttons, passwordWay); ok && r.ways < 2 {
		r.ways++
		r.click(b)
		return Result{}, false
	}
	if b, ok := pickButton(f.Buttons, otherWays); ok && r.others < 2 && !r.typedPass {
		r.others++
		r.env.logf("%s: other ways to sign in", r.site.Name)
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
	if r.site.ShowsAccount && !AccountShown(r.ctx, r.page, r.cred.User) {
		r.env.logf("%s: signed in, but not as the stored account", r.site.Name)
		r.wrongAccount = true
		return false
	}
	if _, wall := guard.LoginWall(snap); wall {
		return false
	}
	// A challenge page can keep the URL (Cloudflare "Um momento...").
	if _, ch := guard.DetectChallenge(snap); ch {
		return false
	}
	if r.site.OutText != nil && r.site.OutText.MatchString(firstN(snap.Text, 1500)) {
		return false
	}
	return true
}

// code reads the verification code from the mailbox and types it.
func (r *run) code(f form) (Result, bool) {
	from := r.site.MailFrom
	if s := r.site.SSO; s != nil && s.MailFrom != nil && s.Pages.MatchString(r.lastURL) {
		from = s.MailFrom // the provider's own code
	}
	if r.env.Mail == nil || from == nil {
		return Result{Status: StatusNeedsOwner, Detail: "asks for an e-mail code and no mailbox is set"}, true
	}
	r.env.logf("%s: waiting for the e-mail code", r.site.Name)
	since := r.started.Add(-time.Minute)
	code, err := r.env.Mail.Code(r.ctx, from, since)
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

var emailRe = regexp.MustCompile(`[A-Za-z0-9._%+*-]+@[A-Za-z0-9-]+(\.[A-Za-z0-9-]+)+`)

// accountMismatch reports an account shown on the page when none of the
// accounts shown is the user's (a masked one, zz*****@example.com, counts
// when its visible part fits).
func accountMismatch(text, user string) (string, bool) {
	found := emailRe.FindAllString(text, -1)
	if len(found) == 0 {
		return "", false
	}
	for _, e := range found {
		if sameAccount(e, user) {
			return "", false
		}
	}
	return found[0], true
}

func sameAccount(shown, user string) bool {
	shown, user = strings.ToLower(shown), strings.ToLower(strings.TrimSpace(user))
	if shown == user {
		return true
	}
	if !strings.Contains(shown, "*") {
		return false
	}
	sl, sd, _ := strings.Cut(shown, "@")
	ul, ud, _ := strings.Cut(user, "@")
	if sd != ud {
		return false
	}
	prefix := strings.TrimRight(strings.SplitN(sl, "*", 2)[0], "*")
	suffix := sl[strings.LastIndex(sl, "*")+1:]
	return strings.HasPrefix(ul, prefix) && strings.HasSuffix(ul, suffix)
}

// maskEmail hides most of an address for reports.
func maskEmail(e string) string {
	local, domain, ok := strings.Cut(e, "@")
	if !ok || len(local) < 3 {
		return "***@" + domain
	}
	return local[:2] + "***@" + domain
}

const accountJS = `(u) => {
  u = u.toLowerCase();
  if ((document.body && document.body.innerText || '').toLowerCase().includes(u)) return true;
  for (const el of document.querySelectorAll('[aria-label],[title]')) {
    const t = ((el.getAttribute('aria-label') || '') + ' ' + (el.getAttribute('title') || '')).toLowerCase();
    if (t.includes(u)) return true;
  }
  return false;
}`

// AccountShown waits up to 15 seconds for a page to show the account's
// e-mail in its text or in an aria-label.
func AccountShown(ctx context.Context, page *rod.Page, user string) bool {
	for i := 0; i < 15; i++ {
		res, err := page.Timeout(5*time.Second).Eval(accountJS, user)
		if err == nil && res.Value.Bool() {
			return true
		}
		if guard.Sleep(ctx, time.Second) != nil {
			return false
		}
	}
	return false
}
