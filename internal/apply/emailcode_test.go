package apply

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"testing"
	"time"
)

func TestEmailCodeWall(t *testing.T) {
	cases := []struct {
		text string
		wall bool
		n    int
	}{
		{"Um código de verificação foi enviado para a***@example.com. Para enviar sua inscrição, digite o código de 8 caracteres para confirmar que você é uma pessoa. Código de segurança", true, 8},
		{"A verification code was sent to a***@example.com. To submit your application, please enter the 8-character code. Security code", true, 8},
		{"We emailed you a 6-digit verification code. Enter the code below.", true, 6},
		{"Enviamos um código de confirmação para o seu e-mail.", true, 0},
		{"Enter the code we sent to your phone by SMS. Verification code", false, 0},
		{"E-mail * Phone * Why do you want to work here?", false, 0},
	}
	for _, c := range cases {
		wall, n := EmailCodeWall(c.text)
		if wall != c.wall || n != c.n {
			t.Errorf("%q: got %v %d, want %v %d", c.text[:40], wall, n, c.wall, c.n)
		}
	}
}

// fakeMail returns a fixed code or error and records the request.
type fakeMail struct {
	code   string
	err    error
	from   *regexp.Regexp
	length int
}

func (f *fakeMail) EmailCode(_ context.Context, from *regexp.Regexp, _ time.Time, length int) (string, error) {
	f.from, f.length = from, length
	return f.code, f.err
}

func TestSubmitEmailCode(t *testing.T) {
	b, base := startBrowser(t)
	cases := []struct {
		name   string
		mail   *fakeMail
		status Status
		note   string
		long   bool // a long posting above the form pushes the code box down
	}{
		{"code read", &fakeMail{code: "aB3dE9fG"}, StatusSubmitted, "", false},
		{"code below a long posting", &fakeMail{code: "aB3dE9fG"}, StatusSubmitted, "", true},
		{"outlook signed out", &fakeMail{err: errors.New("outlook not logged in")}, StatusNeedsOwner, "email code: outlook not logged in", false},
		{"no mailbox", nil, StatusNeedsOwner, "email code: no mailbox set", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			page := open(t, b, base+"/greenhouse-email-code.html")
			if c.long {
				page.MustEval(`() => document.body.insertAdjacentHTML('afterbegin', '<p>' + 'About the role. '.repeat(600) + '</p>')`)
			}
			shot := filepath.Join(t.TempDir(), "apply-greenhouse.png")
			in := Input{Job: Job{ApplyURL: base}, Screenshot: shot}
			in.Job.Company = "Acme"
			if c.mail != nil {
				in.Mail = c.mail
			}
			ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
			defer cancel()
			res, err := common{name: "greenhouse", spec: greenhouseSpec}.submit(ctx, page, in, Result{})
			if err != nil {
				t.Fatal(err)
			}
			if res.Status != c.status || res.Note != c.note {
				t.Fatalf("got %s %q, want %s %q", res.Status, res.Note, c.status, c.note)
			}
			if c.mail != nil && (c.mail.length != 8 || !c.mail.from.MatchString("Greenhouse Security code for your application to Acme")) {
				t.Errorf("asked for length %d from %v", c.mail.length, c.mail.from)
			}
			if c.status == StatusNeedsOwner {
				if _, err := os.Stat(res.Screenshot); err != nil || res.Screenshot == shot {
					t.Errorf("screenshot %q: %v", res.Screenshot, err)
				}
			}
		})
	}
}
