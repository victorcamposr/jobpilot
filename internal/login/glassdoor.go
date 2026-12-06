package login

import "regexp"

// Glassdoor Brasil: e-mail, "Continuar com e-mail", password.
func init() {
	register(Site{
		Name:     "glassdoor",
		Check:    "https://www.glassdoor.com.br/member/profile/index.htm",
		In:       regexp.MustCompile(`glassdoor\.[a-z.]+/member/profile`),
		Reveal:   regexp.MustCompile(`(?i)^(continuar com e-?mail|continue with e-?mail|entrar)$`),
		MailFrom: regexp.MustCompile(`(?i)glassdoor`),
	})
}
