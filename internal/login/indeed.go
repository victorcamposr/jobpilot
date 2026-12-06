package login

import "regexp"

// Indeed: e-mail first, then a one-time code sent by e-mail or a password.
func init() {
	register(Site{
		Name:     "indeed",
		Check:    "https://secure.indeed.com/settings/account",
		In:       regexp.MustCompile(`secure\.indeed\.com/settings`),
		MailFrom: regexp.MustCompile(`(?i)indeed`),
	})
}
