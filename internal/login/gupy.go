package login

import "regexp"

// Gupy candidate portal: the public home keeps the URL, so the "Entrar"
// button and the page text tell signed out from signed in. The sign-in goes
// through LinkedIn (the e-mail form has a captcha).
func init() {
	register(Site{
		Name:     "gupy",
		Check:    "https://portal.gupy.io/applications",
		In:       regexp.MustCompile(`portal\.gupy\.io/((my/)?applications|my-applications|profile|curriculum)`),
		OutText:  regexp.MustCompile(`(?i)cadastrar cv gr[aá]tis`),
		Login:    "https://login.gupy.io/candidates/signin",
		Reveal:   regexp.MustCompile(`(?i)^(entrar|entrar com e-?mail|j[aá] tenho cadastro|fazer login)$`),
		MailFrom: regexp.MustCompile(`(?i)gupy`),
		// The e-mail form holds a Cloudflare Turnstile; "Entrar com
		// LinkedIn" goes through the LinkedIn session of the browser.
		SSO: &SSO{
			Provider: "LinkedIn",
			// The sign-in page shows just the logo and "LinkedIn".
			Button: regexp.MustCompile(`(?i)^((entrar|acessar|continuar|login|sign in|log in|iniciar sesi[oó]n)( com| with| con)( o)? )?linkedin$`),
			Pages:  regexp.MustCompile(`^https://www\.linkedin\.com/`),
			Client: regexp.MustCompile(`(^|\.)gupy\.io$`),
			// LinkedIn asks for its password again before the consent.
			Secret:   "linkedin",
			MailFrom: regexp.MustCompile(`(?i)linkedin`),
		},
	})
}
