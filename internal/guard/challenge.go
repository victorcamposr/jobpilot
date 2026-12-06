package guard

import (
	"net/url"
	"regexp"
	"strings"
)

// Frame is an iframe seen on the page.
type Frame struct {
	Src     string `json:"src"`
	Visible bool   `json:"visible"`
	Width   int    `json:"width"`
	Height  int    `json:"height"`
}

// Snapshot is what challenge detection looks at. The browser package fills
// it from a live page; tests build it by hand.
type Snapshot struct {
	URL    string  `json:"url"`
	Title  string  `json:"title"`
	Text   string  `json:"text"` // visible text, the first few thousand characters
	Frames []Frame `json:"frames"`
	// PasswordField is true when a visible password input is on the page.
	PasswordField bool `json:"passwordField"`
}

// Kind of challenge.
const (
	KindCaptcha    = "captcha"
	KindCheckpoint = "checkpoint"
	KindUnusual    = "unusual_activity"
	KindLoginWall  = "login_wall"
	KindBlocked    = "blocked" // the site refused the request (403, firewall page)
)

// Challenge is a page that asks for a human.
type Challenge struct {
	Kind   string `json:"kind"`
	Reason string `json:"reason"`
}

var (
	captchaFrame = regexp.MustCompile(`(?i)(google\.com/recaptcha|recaptcha\.net|gstatic\.com/recaptcha|hcaptcha\.com|arkoselabs\.com|funcaptcha\.com|challenges\.cloudflare\.com|captcha-delivery\.com|geo\.captcha)`)
	// The reCAPTCHA v3 / invisible badge is on many ordinary forms
	// (Greenhouse, Ashby): it is not a challenge until a puzzle shows.
	invisibleCaptcha = regexp.MustCompile(`(?i)size=invisible|/recaptcha/(api2|enterprise)/(webworker|aframe)`)
	unusualText      = regexp.MustCompile(`(?i)(unusual activity|atividade incomum|atividade suspeita|verify (that )?you are (a )?human|verifique se voc[eê] [eé] humano|confirme que voc[eê] [eé] humano|are you a robot|you a robot\?|not a robot|n[aã]o sou um rob[oô]|let'?s do a quick security check|security verification|press (and|&) hold|too many requests|access denied|acesso negado|checking your browser|checking if the site connection is secure)`)
	blockedTitle     = regexp.MustCompile(`(?i)^(blocked\b|403 forbidden|forbidden$|access denied|attention required)`)
	blockedText      = regexp.MustCompile(`(?i)(sorry, you have been blocked|you have been blocked|request blocked|solicita[cç][aã]o bloqueada|o sistema bloqueou voc[eê])`)
	cloudflareTitle  = regexp.MustCompile(`(?i)^(just a moment|um momento|attention required|one more step)`)
	checkpointPath   = regexp.MustCompile(`(?i)/(checkpoint|challenge|captcha)(/|$|\?)`)
	loginPath        = regexp.MustCompile(`(?i)(/(login|signin|sign-in|sign_in|log-in|entrar|authwall|auth|uas/login|account/login|candidates/signin)(/|$|\?|\.))|^https?://login\.|//login\.live\.com|//accounts\.google\.com`)
	loginText        = regexp.MustCompile(`(?i)\b(sign in|log in|entrar|fa[cç]a login|iniciar sess[aã]o|acesse sua conta)\b`)
)

// DetectChallenge returns the challenge the page shows, if any: a visible
// captcha, a checkpoint URL or an "unusual activity" page. A login form is not
// a challenge here; see LoginWall.
func DetectChallenge(s Snapshot) (Challenge, bool) {
	if u, err := url.Parse(s.URL); err == nil && checkpointPath.MatchString(u.Path) {
		return Challenge{KindCheckpoint, "checkpoint page " + u.Host + u.Path}, true
	}
	for _, f := range s.Frames {
		if !captchaFrame.MatchString(f.Src) || invisibleCaptcha.MatchString(f.Src) {
			continue
		}
		if f.Visible && f.Width >= 60 && f.Height >= 60 {
			return Challenge{KindCaptcha, "captcha frame " + hostOf(f.Src)}, true
		}
	}
	if blockedTitle.MatchString(strings.TrimSpace(s.Title)) {
		return Challenge{KindBlocked, "blocked: " + strings.TrimSpace(s.Title)}, true
	}
	if cloudflareTitle.MatchString(strings.TrimSpace(s.Title)) {
		return Challenge{KindCaptcha, "interstitial: " + strings.TrimSpace(s.Title)}, true
	}
	head := s.Text
	if len(head) > 3000 {
		head = head[:3000]
	}
	if m := blockedText.FindString(head); m != "" {
		return Challenge{KindBlocked, "page says " + strings.ToLower(m)}, true
	}
	if m := unusualText.FindString(head); m != "" {
		return Challenge{KindUnusual, "page says " + strings.ToLower(m)}, true
	}
	return Challenge{}, false
}

// LoginWall reports whether the page is a sign-in page: a login URL, or a
// visible password field next to sign-in wording.
func LoginWall(s Snapshot) (Challenge, bool) {
	if loginPath.MatchString(s.URL) {
		return Challenge{KindLoginWall, "redirected to " + trimURL(s.URL)}, true
	}
	if s.PasswordField && (loginText.MatchString(s.Title) || loginText.MatchString(firstN(s.Text, 2000))) {
		return Challenge{KindLoginWall, "sign-in form on " + trimURL(s.URL)}, true
	}
	return Challenge{}, false
}

func hostOf(raw string) string {
	if u, err := url.Parse(raw); err == nil && u.Host != "" {
		return u.Host
	}
	return raw
}

func trimURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	return u.Host + u.Path
}

func firstN(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}
