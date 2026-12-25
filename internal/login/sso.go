package login

import (
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/victorcamposr/jobpilot/internal/guard"
)

// SSO is a "sign in with <provider>" path a site prefers over its own form
// (Gupy: "Entrar com LinkedIn" skips the captcha of its e-mail form).
//
// It leans on the provider's session in the jobpilot browser: the site's
// own form and the provider's sign-in form are never filled (the stored
// password is the site's, not the provider's), and the provider's consent
// page is accepted only when the request names the expected client.
type SSO struct {
	// Provider is a name for the messages (LinkedIn).
	Provider string
	// Button matches the text of the site's button that starts it.
	Button *regexp.Regexp
	// Pages matches the URL of the provider's pages.
	Pages *regexp.Regexp
	// Client matches the host of the redirect_uri the provider is asked to
	// send the user back to; a consent for another host is refused.
	Client *regexp.Regexp
	// ClientID, when set, must be the client_id of the request.
	ClientID string
	// Secret names the provider's stored sign-in, typed only into the
	// provider's own form when it asks for its password again ("" never).
	Secret string
	// Only: the account exists through the provider alone, so the site
	// needs no stored sign-in of its own, just the provider's.
	Only bool
	// MailFrom matches the sender of the provider's verification e-mails.
	MailFrom *regexp.Regexp
}

var (
	// allowText accepts the provider's consent page.
	allowText = regexp.MustCompile(`(?i)^(allow|permitir|autorizar|aceitar|accept|agree|concordo)$`)
	// continueAs picks the signed-in account on a provider's chooser.
	continueAs = regexp.MustCompile(`(?i)^(continue as|continuar como|entrar como|sign in as)\b`)
	// oauthParam reads one parameter of an OAuth request, also when it is
	// nested (escaped) in another parameter.
	redirectParam = regexp.MustCompile(`(?i)[?&]redirect_uri=([^&#]+)`)
	clientIDParam = regexp.MustCompile(`(?i)[?&]client_id=([^&#]+)`)
	// ssoFailed is a site's message that the provider sign-in did not go
	// through (Devise: "Não foi possível se autenticar com LinkedIn").
	ssoFailed = regexp.MustCompile(`(?i)(n[aã]o foi poss[ií]vel (se )?autentic(ar|á-lo)[^.]{0,40} com|could not authenticate you from|authentication (with \w+ )?failed|falha (na|ao) autentica)`)
)

// ssoStep handles one page of the single sign-on. handled is false on the
// site's own pages before the SSO button shows up: the common steps (a
// reveal button that leads to the sign-in page) go on.
func (r *run) ssoStep(snap guard.Snapshot, f form) (res Result, done, handled bool) {
	s := r.site.SSO
	if s.Pages.MatchString(snap.URL) {
		r.ssoPages++
		req, ok := oauthRequest(snap.URL)
		if !ok {
			// LinkedIn's consent (/oauth/v2/login-success) keeps the
			// request out of the URL and names the client in its text.
			req, ok = redirectNamed(snap.Text)
		}
		if ok {
			if why := s.refuse(req); why != "" {
				return Result{Status: StatusNeedsOwner, Detail: why}, true, true
			}
		}
		if r.providerTyped && !f.Password && smsOrApp.MatchString(firstN(snap.Text, 2000)) {
			return Result{Status: StatusNeedsOwner, Detail: s.Provider + " asks for an SMS code or an app approval"}, true, true
		}
		if f.Password || f.Email {
			// The provider asks for its own password again before a
			// consent (LinkedIn's "Olá novamente"): only its stored
			// sign-in goes there, on its own pages, once.
			return r.providerSignIn(f)
		}
		if ok {
			if b, found := pickButton(f.Buttons, allowText); found && r.consents < 2 {
				r.consents++
				r.env.logf("%s: %s consent for %s (%q)", r.site.Name, s.Provider, req.host, b.Text)
				r.click(b)
				return Result{}, false, true
			}
			if b, found := pickButton(f.Buttons, continueAs); found && r.consents < 2 {
				r.consents++
				r.env.logf("%s: %s account chooser (%q)", r.site.Name, s.Provider, b.Text)
				r.click(b)
				return Result{}, false, true
			}
		}
		if r.ssoPages > 8 {
			return Result{Status: StatusNeedsOwner, Detail: "stuck on the " + s.Provider + " page " + shortURL(snap.URL)}, true, true
		}
		return Result{}, false, true
	}
	if !r.ssoClicked {
		if b, ok := pickButton(f.Buttons, s.Button); ok {
			r.ssoClicked = true
			r.env.logf("%s: sign in with %s (%q)", r.site.Name, s.Provider, b.Text)
			r.click(b)
			return Result{}, false, true
		}
		if f.Password || f.Email {
			// The site's own form without the button (yet): never fill it,
			// its captcha is what the SSO goes around.
			if r.ssoBack++; r.ssoBack < 3 {
				return Result{}, false, true
			}
			return Result{Status: StatusNeedsOwner, Detail: "no \"" + s.Provider + "\" button on the sign-in page " + shortURL(snap.URL)}, true, true
		}
		return Result{}, false, false
	}
	// Back on the site: never type its password; check the session.
	// A failed token exchange on the site's side ("Invalid credentials"
	// from an OAuth callback) is a flake: start the SSO again, twice.
	if ssoFailed.MatchString(firstN(snap.Text, 2000)) && r.ssoRetries < 2 {
		r.ssoRetries++
		r.ssoClicked, r.backFromSSO, r.ssoBack = false, false, 0
		r.env.logf("%s: the site says the %s sign-in failed, trying again", r.site.Name, s.Provider)
		_ = guard.Sleep(r.ctx, 3*time.Second)
		return Result{}, false, true
	}
	if !r.backFromSSO {
		r.backFromSSO, r.ssoBack = true, 0
	}
	if r.signedIn(snap) {
		return Result{Status: StatusSignedIn, Detail: "with " + s.Provider + ", " + shortURL(snap.URL)}, true, true
	}
	if r.ssoBack++; r.ssoBack >= 4 {
		res, _ := r.verify()
		if res.Status == StatusFailed {
			res.Status = StatusNeedsOwner
			res.Detail = "after the " + s.Provider + " sign-in: " + res.Detail
		}
		return res, true, true
	}
	return Result{}, false, true
}

// providerSignIn types the provider's stored sign-in into its own form.
func (r *run) providerSignIn(f form) (Result, bool, bool) {
	s := r.site.SSO
	gone := Result{Status: StatusNeedsOwner, Detail: s.Provider + " asks to sign in again and no " + s.Provider + " sign-in is stored (jobpilot secret set " + s.Secret + ")"}
	if s.Secret == "" {
		return gone, true, true
	}
	cred, err := r.env.Secrets.Get(s.Secret)
	if err != nil {
		return gone, true, true
	}
	if r.providerTyped {
		// Back on the form after one try: never type again.
		if f.Password && f.PasswordValue {
			if r.stalls++; r.stalls < 4 {
				return Result{}, false, true
			}
		}
		if r.consents > 0 && !r.ssoRestarted {
			// The consent page came after the password, so the provider took
			// it and lost the request on the way back. Start again from the
			// site, once, like a new sign-in: the provider mostly asks for
			// the password again there, and takes it.
			r.ssoRestarted, r.providerTyped = true, false
			r.ssoClicked, r.backFromSSO, r.ssoBack, r.ssoPages = false, false, 0, 0
			r.env.logf("%s: %s lost the request after the consent, starting again from the site", r.site.Name, s.Provider)
			start := r.site.Login
			if start == "" {
				start = r.site.Check
			}
			if err := r.open(start); err != nil {
				return Result{Status: StatusFailed, Detail: "open " + shortURL(start) + ": " + err.Error()}, true, true
			}
			return Result{}, false, true
		}
		return Result{Status: StatusNeedsOwner, Detail: s.Provider + " did not take its stored password (not retried)"}, true, true
	}
	if f.Email && !strings.EqualFold(strings.TrimSpace(f.EmailValue), cred.User) {
		if err := r.typeInto("email", cred.User); err != nil {
			return Result{Status: StatusFailed, Detail: "type the " + s.Provider + " user: " + err.Error()}, true, true
		}
	}
	if !f.Password {
		r.submit(f, "email")
		return Result{}, false, true
	}
	if err := r.typeInto("password", cred.Password); err != nil {
		return Result{Status: StatusFailed, Detail: "type the " + s.Provider + " password: " + err.Error()}, true, true
	}
	r.providerTyped = true
	r.env.logf("%s: %s password sent on %s", r.site.Name, s.Provider, shortURL(r.lastURL))
	r.submit(f, "password")
	return Result{}, false, true
}

// oauthReq is what an OAuth authorization URL asks for.
type oauthReq struct {
	host, clientID string
}

// oauthRequest reads the redirect_uri host and the client_id of a provider
// URL, unescaping nested parameters (a sign-in page that carries the
// authorization request in its own redirect parameter).
func oauthRequest(raw string) (oauthReq, bool) {
	s := raw
	for i := 0; i < 3; i++ {
		if m := redirectParam.FindStringSubmatch(s); m != nil {
			redirect, err := url.QueryUnescape(m[1])
			if err != nil {
				return oauthReq{}, false
			}
			u, err := url.Parse(redirect)
			if err != nil || u.Host == "" {
				return oauthReq{}, false
			}
			var id string
			if c := clientIDParam.FindStringSubmatch(s); c != nil {
				id, _ = url.QueryUnescape(c[1])
			}
			return oauthReq{host: strings.ToLower(u.Hostname()), clientID: id}, true
		}
		next, err := url.QueryUnescape(s)
		if err != nil || next == s {
			break
		}
		s = next
	}
	return oauthReq{}, false
}

var redirectText = regexp.MustCompile(`(?i)(redirecionaremos voc[eê] (ao|à|para)|we'?ll redirect you to|you will be redirected to|ser[aá] redirecionad[oa] (ao|à|para))\s*(https?://[^\s]+)`)

// redirectNamed reads the host a consent page says it sends the user to
// ("Redirecionaremos você ao https://secure-v2.gupy.io").
func redirectNamed(text string) (oauthReq, bool) {
	m := redirectText.FindStringSubmatch(strings.Join(strings.Fields(text), " "))
	if m == nil {
		return oauthReq{}, false
	}
	u, err := url.Parse(strings.TrimRight(m[len(m)-1], ".,;)"))
	if err != nil || u.Hostname() == "" {
		return oauthReq{}, false
	}
	return oauthReq{host: strings.ToLower(u.Hostname())}, true
}

// refuse says why a consent request is not for the expected client.
func (s *SSO) refuse(req oauthReq) string {
	if s.Client == nil || !s.Client.MatchString(req.host) {
		return s.Provider + " consent asked for " + req.host + ", not the expected client (refused)"
	}
	if s.ClientID != "" && req.clientID != s.ClientID {
		return s.Provider + " consent asked for client " + req.clientID + ", not the expected one (refused)"
	}
	return ""
}
