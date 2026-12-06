package login

import "regexp"

// Microsoft account: e-mail, Next, password, "Stay signed in?".
func init() {
	register(Site{
		Name:  "outlook",
		Check: OutlookURL,
		In:    regexp.MustCompile(`outlook\.live\.com/mail`),
		Login: "https://login.live.com/login.srf?wa=wsignin1.0&wreply=https%3a%2f%2foutlook.live.com%2fowa%2f",
		// The mailbox cannot read its own sign-in code.
		MailFrom:    nil,
		NoAccount:   regexp.MustCompile(`(?i)(that microsoft account doesn'?t exist|essa conta da microsoft n[aã]o existe)`),
		BadPassword: regexp.MustCompile(`(?i)(your account or password is incorrect|sua conta ou senha est[aá] incorreta)`),
	})
}
