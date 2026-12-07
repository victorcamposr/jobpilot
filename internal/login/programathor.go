package login

import "regexp"

// Programathor: Devise sign-in form; the session cookie lasts only while
// the browser runs, so an application signs in first.
func init() {
	register(Site{
		Name:        "programathor",
		Check:       "https://programathor.com.br/user/dashboard",
		In:          regexp.MustCompile(`programathor\.com\.br/user/(dashboard|opportunities|my_applications)`),
		Login:       "https://programathor.com.br/users/sign_in",
		MailFrom:    regexp.MustCompile(`(?i)programathor`),
		SSO:         linkedInSSO(nil, regexp.MustCompile(`(^|\.)programathor\.com\.br$`)),
		BadPassword: regexp.MustCompile(`(?i)(e-?mail ou senha inv[aá]lidos|invalid email or password)`),
	})
}
