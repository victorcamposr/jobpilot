package login

import "regexp"

// Catho: the candidate area sends a signed-out visitor to the home page.
func init() {
	register(Site{
		Name:     "catho",
		Check:    "https://www.catho.com.br/area-candidato/",
		In:       regexp.MustCompile(`catho\.com\.br/area-candidato`),
		Login:    "https://seguro.catho.com.br/signin/",
		Reveal:   regexp.MustCompile(`(?i)^(entrar|sou candidato|candidato|entrar como candidato)$`),
		MailFrom: regexp.MustCompile(`(?i)catho`),
	})
}
