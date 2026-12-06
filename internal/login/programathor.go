package login

import "regexp"

// Programathor: Devise sign-in form.
func init() {
	register(Site{
		Name:        "programathor",
		Check:       "https://programathor.com.br/users/edit",
		In:          regexp.MustCompile(`programathor\.com\.br/users/edit`),
		Login:       "https://programathor.com.br/users/sign_in",
		MailFrom:    regexp.MustCompile(`(?i)programathor`),
		BadPassword: regexp.MustCompile(`(?i)(e-?mail ou senha inv[aá]lidos|invalid email or password)`),
	})
}
