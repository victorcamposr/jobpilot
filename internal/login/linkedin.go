package login

import "regexp"

// LinkedIn: one form with e-mail and password; a new device may get an
// e-mail PIN (/checkpoint/challenge) or an app approval.
func init() {
	register(Site{
		Name:        "linkedin",
		Check:       "https://www.linkedin.com/feed/",
		In:          regexp.MustCompile(`linkedin\.com/feed`),
		Login:       "https://www.linkedin.com/login",
		MailFrom:    regexp.MustCompile(`(?i)linkedin`),
		NoAccount:   regexp.MustCompile(`(?i)(couldn'?t find a linkedin account|n[aã]o encontramos uma conta do linkedin)`),
		BadPassword: regexp.MustCompile(`(?i)(wrong password|senha incorreta|that'?s not the right password)`),
	})
}

// linkedInButton is an "Entrar com LinkedIn" button with its verb; a bare
// "LinkedIn" is usually a footer link to the site's company page.
var linkedInButton = regexp.MustCompile(`(?i)^(entrar|acessar|continuar|cadastrar|cadastre-se|login|sign in|sign up|log in|iniciar sesi[oó]n)( com| with| con| via| pelo)( o)? linkedin$`)

// linkedInSSO is the "sign in with LinkedIn" path of a site whose OAuth
// redirect host matches client. LinkedIn may ask for its own password
// again before the consent: only its stored sign-in goes there.
func linkedInSSO(button, client *regexp.Regexp) *SSO {
	if button == nil {
		button = linkedInButton
	}
	return &SSO{
		Provider: "LinkedIn",
		Button:   button,
		Pages:    regexp.MustCompile(`^https://www\.linkedin\.com/`),
		Client:   client,
		Secret:   "linkedin",
		MailFrom: regexp.MustCompile(`(?i)linkedin`),
	}
}
