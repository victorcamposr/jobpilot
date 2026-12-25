package login

import "regexp"

// Sólides Vagas: one account for every company's page, opened with "Entrar
// com Linkedin", so there is no password of its own. Without a session the
// resume page redirects to the sign-in host.
func init() {
	sso := linkedInSSO(nil, regexp.MustCompile(`(^|\.)solides\.com\.br$`))
	sso.Only = true
	register(Site{
		Name:     "solides",
		Check:    "https://perfil.vagas.solides.com.br/curriculo",
		In:       regexp.MustCompile(`^https://perfil\.vagas\.solides\.com\.br/`),
		Login:    "https://auth.vagas.solides.com.br/sign-in",
		MailFrom: regexp.MustCompile(`(?i)s[oó]lides`),
		SSO:      sso,
	})
}
