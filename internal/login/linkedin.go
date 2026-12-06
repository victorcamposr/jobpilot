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
