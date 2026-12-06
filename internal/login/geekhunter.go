package login

import "regexp"

// GeekHunter: the dashboard redirects to /pt/entrar when signed out.
func init() {
	register(Site{
		Name:     "geekhunter",
		Check:    "https://www.geekhunter.com.br/candidates/dashboard",
		In:       regexp.MustCompile(`geekhunter\.com(\.br)?/(candidates?|app)/`),
		Reveal:   regexp.MustCompile(`(?i)^(sou dev|sou candidato|candidato|entrar como (dev|candidato)|entrar com e-?mail)$`),
		MailFrom: regexp.MustCompile(`(?i)geekhunter`),
	})
}
