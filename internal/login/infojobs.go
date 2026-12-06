package login

import "regexp"

// InfoJobs Brasil: login.infojobs.com.br, e-mail and password.
func init() {
	register(Site{
		Name:     "infojobs",
		Check:    "https://www.infojobs.com.br/candidate/",
		In:       regexp.MustCompile(`infojobs\.com\.br/candidate`),
		MailFrom: regexp.MustCompile(`(?i)infojobs`),
	})
}
