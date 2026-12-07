package login

import (
	"net/url"
	"regexp"
	"strings"
)

// Microsoft account: e-mail, Next, password, "Stay signed in?".
func init() {
	register(Site{
		Name:  "outlook",
		Check: OutlookURL,
		In:    regexp.MustCompile(`outlook\.live\.com/mail`),
		Hint:  microsoftHint,
		// Edge may sign Outlook in to the Windows account by itself.
		ShowsAccount: true,
		Login:        "https://login.live.com/login.srf?wa=wsignin1.0&wreply=https%3a%2f%2foutlook.live.com%2fowa%2f",
		// The mailbox cannot read its own sign-in code.
		MailFrom:    nil,
		NoAccount:   regexp.MustCompile(`(?i)(that microsoft account doesn'?t exist|essa conta da microsoft n[aã]o existe)`),
		BadPassword: regexp.MustCompile(`(?i)(your account or password is incorrect|sua conta ou senha est[aá] incorreta)`),
	})
}

// microsoftHint points the Microsoft OAuth page to the stored account
// (login_hint) and asks for a fresh sign-in (prompt=login), so it does not
// reuse the Windows account Edge signed in with by itself.
func microsoftHint(pageURL, user string) string {
	u, err := url.Parse(pageURL)
	if err != nil || u.Host != "login.live.com" || !strings.HasPrefix(u.Path, "/oauth20_authorize") {
		return ""
	}
	q := u.Query()
	if strings.EqualFold(q.Get("login_hint"), user) && q.Get("prompt") == "" {
		return ""
	}
	q.Del("username")
	q.Set("prompt", "login")
	q.Set("login_hint", user)
	u.RawQuery = q.Encode()
	return u.String()
}
