package login

import "regexp"

// Gupy candidate portal: the public home keeps the URL, so the "Entrar"
// button and the page text tell signed out from signed in.
func init() {
	register(Site{
		Name:     "gupy",
		Check:    "https://portal.gupy.io/applications",
		In:       regexp.MustCompile(`portal\.gupy\.io/(applications|my-applications|profile|curriculum)`),
		OutText:  regexp.MustCompile(`(?i)cadastrar cv gr[aá]tis`),
		Login:    "https://login.gupy.io/candidates/signin",
		Reveal:   regexp.MustCompile(`(?i)^(entrar|entrar com e-?mail|j[aá] tenho cadastro|fazer login)$`),
		MailFrom: regexp.MustCompile(`(?i)gupy`),
	})
}
