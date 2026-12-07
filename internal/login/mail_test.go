package login

import (
	"regexp"
	"testing"
	"time"
)

func TestExtractCode(t *testing.T) {
	cases := []struct {
		name, body, want string
	}{
		{"linkedin html", `<html><head><style>.x{color:#123456}</style></head><body><table><tr><td>Hi Ana,</td></tr>
<tr><td>Here&#39;s your verification code: <b>482913</b></td></tr><tr><td>This code expires in 15 minutes.</td></tr>
<tr><td>LinkedIn Corporation, 1000 W Maude Ave, Sunnyvale, CA 94085</td></tr><tr><td>&copy; 2026</td></tr></table></body></html>`, "482913"},
		{"gupy pt", `<div><p>Olá!</p><p>Seu código de acesso à Gupy é:</p><h1 style="letter-spacing:4px">7319</h1><p>Ele vale por 10 minutos.</p><p>Gupy, 2026. Av. Paulista 1000.</p></div>`, "7319"},
		{"split code", `<p>Your Indeed one-time passcode</p><p>Use this code to sign in: 581 274</p><p>Indeed 2026</p>`, "581274"},
		{"code before word", `<p><strong>905512</strong> is your Glassdoor verification code.</p>`, "905512"},
		{"year is not a code", `<p>Confirm your account. Sent on 06/12/2026 at 10:41. Your code is 66120.</p>`, "66120"},
		{"no keyword", `<p>Welcome to Catho! Call us at 4003 1234.</p>`, ""},
		{"code is 8 digits", `<p>Código de verificação: 12345678</p>`, "12345678"},
	}
	for _, c := range cases {
		got, ok := ExtractCode(TextFromHTML(c.body))
		if got != c.want || ok != (c.want != "") {
			t.Errorf("%s: got %q %v, want %q", c.name, got, ok, c.want)
		}
	}
}

func TestExtractAlnumCode(t *testing.T) {
	cases := []struct {
		name, body, want string
	}{
		{"greenhouse", `<p>Hi Ana,</p><p>Copy and paste this code into the security code field on your application:</p><h2>aB3dE9fG</h2><p>Thank you, Greenhouse Recruiting</p>`, "aB3dE9fG"},
		{"all caps", `<p>Security code for your application to Acme</p><p>Your code: QWERTYUI</p>`, "QWERTYUI"},
		{"pt", `<p>Seu código de segurança é 7hK2pQ9z. Obrigado pelo interesse.</p>`, "7hK2pQ9z"},
		{"words only", `<p>Security code for your application. Thank you, Greenhouse Recruiting.</p>`, ""},
		{"no keyword", `<p>Welcome aB3dE9fG</p>`, ""},
	}
	for _, c := range cases {
		got, ok := ExtractAlnumCode(TextFromHTML(c.body), 8)
		if got != c.want || ok != (c.want != "") {
			t.Errorf("%s: got %q %v, want %q", c.name, got, ok, c.want)
		}
	}
}

func TestListTime(t *testing.T) {
	now := time.Date(2026, 12, 6, 14, 30, 0, 0, time.Local)
	cases := []struct {
		text string
		want string // "" means not today
	}{
		{"LinkedIn Your verification code 14:25 Here's your code", "14:25"},
		{"Gupy Seu código 2:27 PM", "14:27"},
		{"Indeed Your passcode Sáb 14:20", ""},
		{"Catho Bem-vindo 05/12/2026", ""},
		{"Glassdoor code 23:50", ""}, // later than now: yesterday's
		{"no time here", ""},
	}
	for _, c := range cases {
		got, ok := ListTime(c.text, now)
		s := ""
		if ok {
			s = got.Format("15:04")
		}
		if s != c.want {
			t.Errorf("%q: got %q, want %q", c.text, s, c.want)
		}
	}
}

func TestExtractLink(t *testing.T) {
	body := `<a href="https://www.example.com/help">help</a> <a href='https://accounts.example.com/confirm?token=abc&amp;u=1'>Confirmar e-mail</a>`
	got, ok := ExtractLink(body, regexp.MustCompile(`/confirm`))
	if !ok || got != "https://accounts.example.com/confirm?token=abc&u=1" {
		t.Fatalf("got %q %v", got, ok)
	}
}

func TestAccountMismatch(t *testing.T) {
	user := "ana.example@outlook.com"
	cases := []struct {
		text string
		bad  bool
	}{
		{"Microsoft other.person@outlook.com Entrar de outra forma", true},
		{"Microsoft ana.example@outlook.com Digite a senha", false},
		{"Envie um código para an*****@outlook.com", false},
		{"Envie um código para zz*****@outlook.com", true},
		{"Entrar Esqueceu a senha?", false},
	}
	for _, c := range cases {
		if _, bad := accountMismatch(c.text, user); bad != c.bad {
			t.Errorf("%q: mismatch %v, want %v", c.text, bad, c.bad)
		}
	}
}
