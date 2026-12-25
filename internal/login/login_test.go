package login

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/victorcamposr/jobpilot/internal/browser"
	"github.com/victorcamposr/jobpilot/internal/secret"
)

func TestNoCredentials(t *testing.T) {
	env := &Env{Secrets: secret.NewMemory()}
	for _, s := range Sites() {
		r := Run(context.Background(), env, s)
		if r.Status != StatusNoCredentials {
			t.Errorf("%s: %s (%s)", s.Name, r.Status, r.Detail)
		}
	}
}

// A site opened only through its provider asks for the provider's sign-in and
// never gets that password for its own form.
func TestSSOOnlyCredential(t *testing.T) {
	st := secret.NewMemory()
	s, _ := Get("solides")
	if _, err := s.credential(st); !errors.Is(err, secret.ErrNotFound) {
		t.Fatalf("without the provider's sign-in: %v", err)
	}
	if err := st.Set(secret.Credential{Site: "linkedin", User: "ana@example.com", Password: "x"}); err != nil {
		t.Fatal(err)
	}
	if c, err := s.credential(st); err != nil || c.User != "" || c.Password != "" {
		t.Fatalf("got %v, %v; want an empty credential", c.User, err)
	}
	g, _ := Get("gupy")
	if _, err := g.credential(st); !errors.Is(err, secret.ErrNotFound) {
		t.Fatalf("gupy keeps its own sign-in: %v", err)
	}
}

func TestSites(t *testing.T) {
	want := []string{"outlook", "catho", "geekhunter", "glassdoor", "gupy", "indeed", "infojobs", "linkedin", "programathor", "solides"}
	var got []string
	for _, s := range Sites() {
		got = append(got, s.Name)
		if s.Check == "" || s.In == nil {
			t.Errorf("%s: no check page", s.Name)
		}
		if s.Name != "outlook" && s.MailFrom == nil {
			t.Errorf("%s: no mail sender", s.Name)
		}
	}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("sites = %v", got)
	}
}

const (
	testUser = "ana@example.com"
	testPass = "Correct-horse-9"
	testCode = "482913"
)

// fakeSite serves a two-step sign-in (e-mail, then password), an optional
// e-mail code step, a "stay signed in" prompt and an Outlook-like inbox.
type fakeSite struct {
	mode       string // "", "code", "human"
	passPosts  atomic.Int32
	codeTyped  atomic.Value
	mailSentAt time.Time
}

func page(title, body string) string {
	return `<!doctype html><html><head><title>` + title + `</title></head><body>` + body + `</body></html>`
}

func (f *fakeSite) handler() http.Handler {
	mux := http.NewServeMux()
	signedIn := func(r *http.Request) bool { c, err := r.Cookie("s"); return err == nil && c.Value == "ok" }
	setIn := func(w http.ResponseWriter) { http.SetCookie(w, &http.Cookie{Name: "s", Value: "ok", Path: "/"}) }
	mux.HandleFunc("/account", func(w http.ResponseWriter, r *http.Request) {
		if !signedIn(r) {
			http.Redirect(w, r, "/login", http.StatusFound)
			return
		}
		fmt.Fprint(w, page("My account", `<h1>Your account</h1>`))
	})
	mux.HandleFunc("/login", func(w http.ResponseWriter, r *http.Request) {
		if f.mode == "human" {
			fmt.Fprint(w, page("Check", `<p>Please verify you are human to continue.</p>`))
			return
		}
		msg := ""
		if r.Method == http.MethodPost {
			r.ParseForm()
			if r.FormValue("email") == testUser {
				http.Redirect(w, r, "/password", http.StatusSeeOther)
				return
			}
			msg = `<p class="err">No account found with this e-mail.</p>`
		}
		fmt.Fprint(w, page("Sign in", msg+`<form method="post"><label for="e">E-mail</label><input id="e" type="email" name="email"><button type="submit">Next</button></form><a href="/help">Help</a>`))
	})
	mux.HandleFunc("/password", func(w http.ResponseWriter, r *http.Request) {
		msg := ""
		if r.Method == http.MethodPost {
			r.ParseForm()
			f.passPosts.Add(1)
			if r.FormValue("password") == testPass {
				if f.mode == "code" {
					f.mailSentAt = time.Now()
					http.Redirect(w, r, "/code", http.StatusSeeOther)
					return
				}
				setIn(w)
				http.Redirect(w, r, "/stay", http.StatusSeeOther)
				return
			}
			msg = `<p class="err">Wrong password. Try again.</p>`
		}
		fmt.Fprint(w, page("Sign in", msg+`<h1>Sign in</h1><form method="post"><input type="password" name="password"><button type="submit">Sign in</button></form>`))
	})
	mux.HandleFunc("/code", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			r.ParseForm()
			code := strings.Join(r.Form["d"], "")
			f.codeTyped.Store(code)
			if code == testCode {
				setIn(w)
				http.Redirect(w, r, "/stay", http.StatusSeeOther)
				return
			}
		}
		var boxes strings.Builder
		for i := 0; i < 6; i++ {
			boxes.WriteString(`<input type="text" maxlength="1" name="d" style="width:30px">`)
		}
		fmt.Fprint(w, page("Verify", `<p>We sent a verification code to your e-mail.</p><form method="post">`+boxes.String()+`<button type="submit">Verify</button></form>`))
	})
	mux.HandleFunc("/stay", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, page("Stay", `<p>Stay signed in?</p><a href="/account" role="button">No</a> <a href="/account" role="button">Yes</a>`))
	})
	mux.HandleFunc("/mail", func(w http.ResponseWriter, r *http.Request) {
		items := `<div role="option" aria-label="Old Corp Your verification code 111111 Sáb 09:00">old</div>`
		if !f.mailSentAt.IsZero() {
			items = `<div role="option" aria-label="Acme <no-reply@acme.test> Your verification code ` + f.mailSentAt.Format("15:04") + `">Use ` + testCode + ` to sign in</div>` + items
		}
		fmt.Fprint(w, page("Mail", `<div role="listbox">`+items+`</div>`))
	})
	return mux
}

func launch(t *testing.T) *browser.Browser {
	t.Helper()
	if testing.Short() {
		t.Skip("short")
	}
	bin, err := browser.Find("")
	if err != nil {
		t.Skip("no browser:", err)
	}
	b, err := browser.Launch(context.Background(), browser.Options{Bin: bin, ProfileDir: filepath.Join(t.TempDir(), "browser"), Mode: browser.Headless})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { b.Close() })
	return b
}

func TestFlows(t *testing.T) {
	b := launch(t)
	cases := []struct {
		name, mode, user, pass string
		want                   Status
		passPosts              int32
	}{
		{"password", "", testUser, testPass, StatusSignedIn, 1},
		{"email code", "code", testUser, testPass, StatusSignedIn, 1},
		{"wrong password", "", testUser, "nope-nope-1", StatusBadCredentials, 1},
		{"no account", "", "other@example.com", testPass, StatusNoAccount, 0},
		{"human check", "human", testUser, testPass, StatusNeedsOwner, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			fs := &fakeSite{mode: c.mode}
			srv := httptest.NewServer(fs.handler())
			defer srv.Close()
			// A fresh cookie jar per case: clear the cookies of the browser.
			if err := b.SetCookies(nil); err != nil {
				t.Fatal(err)
			}
			mem := secret.NewMemory()
			mem.Set(secret.Credential{Site: "fake", User: c.user, Password: c.pass})
			env := &Env{Browser: b, Secrets: mem, ShotDir: t.TempDir(), Timeout: 60 * time.Second, Log: t.Logf,
				Mail: &Mailbox{Browser: b, URL: srv.URL + "/mail", In: regexp.MustCompile(`/mail`), Poll: 500 * time.Millisecond, Wait: 10 * time.Second}}
			site := Site{Name: "fake", Check: srv.URL + "/account", In: regexp.MustCompile(`/account$`), MailFrom: regexp.MustCompile(`(?i)acme`)}
			r := Run(context.Background(), env, site)
			if r.Status != c.want {
				t.Fatalf("status %s (%s), want %s", r.Status, r.Detail, c.want)
			}
			if n := fs.passPosts.Load(); n != c.passPosts {
				t.Fatalf("password sent %d times, want %d", n, c.passPosts)
			}
			if strings.Contains(r.Detail, c.pass) {
				t.Fatal("the result shows the password")
			}
			if c.want == StatusSignedIn {
				again := Run(context.Background(), env, site)
				if again.Status != StatusAlready {
					t.Fatalf("second run: %s (%s)", again.Status, again.Detail)
				}
			}
			if c.mode == "code" {
				if got, _ := fs.codeTyped.Load().(string); got != testCode {
					t.Fatalf("code typed %q", got)
				}
			}
		})
	}
}

// fakeSSO serves a site whose sign-in page offers "Sign in with Acme ID"
// next to its own form, and the provider's consent page on /oauth/.
type fakeSSO struct {
	srv           *httptest.Server
	redirect      string // redirect_uri the site asks for ("" = its own callback)
	signedOut     bool   // the provider shows its sign-in form
	loseConsents  int32  // the first consents end on the sign-in form again
	loseSession   bool   // a lost consent also signs the user out
	allowed       atomic.Int32
	formPosted    atomic.Int32
	providerPosts atomic.Int32
}

func (f *fakeSSO) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/account", func(w http.ResponseWriter, r *http.Request) {
		if c, err := r.Cookie("s"); err != nil || c.Value != "ok" {
			http.Redirect(w, r, "/signin", http.StatusFound)
			return
		}
		fmt.Fprint(w, page("My account", `<h1>Your account</h1>`))
	})
	mux.HandleFunc("/signin", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			f.formPosted.Add(1)
		}
		redirect := f.redirect
		if redirect == "" {
			redirect = f.srv.URL + "/callback"
		}
		auth := "/oauth/authorize?response_type=code&client_id=c1&redirect_uri=" + redirect + "&state=xyz"
		fmt.Fprint(w, page("Sign in", `<form method="post"><input type="email" name="email"><input type="password" name="password"><button type="submit">Sign in</button></form><a href="`+auth+`">Sign in with Acme ID</a>`))
	})
	mux.HandleFunc("/oauth/authorize", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			r.ParseForm()
			f.providerPosts.Add(1)
			if r.FormValue("session_key") == testUser && r.FormValue("session_password") == "provider-pass-1" {
				f.signedOut = false
			}
		}
		if f.signedOut {
			fmt.Fprint(w, page("Acme ID", `<p>Welcome back</p><form method="post"><input type="email" name="session_key" value="`+testUser+`"><input type="password" name="session_password"><button type="submit">Sign in</button></form>`))
			return
		}
		back := r.URL.Query().Get("redirect_uri") + "?code=1"
		fmt.Fprint(w, page("Acme ID", `<p>Example Site wants to use your Acme ID profile.</p><a href="/oauth/deny">Cancel</a> <a href="/oauth/allow?to=`+back+`" role="button">Allow</a>`))
	})
	mux.HandleFunc("/oauth/login", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			f.providerPosts.Add(1)
		}
		fmt.Fprint(w, page("Acme ID", `<p>Welcome back</p><form method="post"><input type="email" name="session_key"><input type="password" name="session_password"><button type="submit">Sign in</button></form>`))
	})
	mux.HandleFunc("/oauth/allow", func(w http.ResponseWriter, r *http.Request) {
		if f.allowed.Add(1) <= f.loseConsents {
			f.signedOut = f.loseSession
			http.Redirect(w, r, "/oauth/login", http.StatusFound)
			return
		}
		http.Redirect(w, r, r.URL.Query().Get("to"), http.StatusFound)
	})
	mux.HandleFunc("/callback", func(w http.ResponseWriter, r *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: "s", Value: "ok", Path: "/"})
		http.Redirect(w, r, "/account", http.StatusFound)
	})
	return mux
}

func TestSSO(t *testing.T) {
	b := launch(t)
	cases := []struct {
		name, redirect string
		signedOut      bool
		want           Status
		allowed        int32
		typed          int32 // passwords sent to the provider; 0: none stored
		lose           int32 // consents lost
		loseSession    bool
	}{
		{"consent", "", false, StatusSignedIn, 1, 0, 0, false},
		{"foreign client", "https://evil.example/callback", false, StatusNeedsOwner, 0, 0, 0, false},
		{"provider signed out", "", true, StatusNeedsOwner, 0, 0, 0, false},
		{"provider asks its password again", "", true, StatusSignedIn, 1, 1, 0, false},
		{"provider loses the consent", "", true, StatusSignedIn, 2, 1, 1, false},
		{"provider loses the consent and the session", "", true, StatusSignedIn, 2, 2, 1, true},
		{"provider keeps losing them", "", true, StatusNeedsOwner, 2, 2, 9, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			fs := &fakeSSO{redirect: c.redirect, signedOut: c.signedOut, loseConsents: c.lose, loseSession: c.loseSession}
			fs.srv = httptest.NewServer(fs.handler())
			defer fs.srv.Close()
			if err := b.SetCookies(nil); err != nil {
				t.Fatal(err)
			}
			mem := secret.NewMemory()
			mem.Set(secret.Credential{Site: "fake", User: testUser, Password: testPass})
			provider := ""
			if c.typed > 0 {
				provider = "acme-id"
				mem.Set(secret.Credential{Site: "acme-id", User: testUser, Password: "provider-pass-1"})
			}
			env := &Env{Browser: b, Secrets: mem, ShotDir: t.TempDir(), Timeout: 60 * time.Second, Log: t.Logf}
			site := Site{Name: "fake", Check: fs.srv.URL + "/account", In: regexp.MustCompile(`/account$`),
				MailFrom: regexp.MustCompile(`(?i)acme`),
				SSO: &SSO{Provider: "Acme ID", Button: regexp.MustCompile(`(?i)^sign in with acme id$`),
					Pages: regexp.MustCompile(`/oauth/`), Client: regexp.MustCompile(`^127\.0\.0\.1$`), Secret: provider}}
			r := Run(context.Background(), env, site)
			if r.Status != c.want {
				t.Fatalf("status %s (%s), want %s", r.Status, r.Detail, c.want)
			}
			if n := fs.allowed.Load(); n != c.allowed {
				t.Fatalf("consent given %d times, want %d", n, c.allowed)
			}
			if n := fs.formPosted.Load(); n != 0 {
				t.Fatalf("the site's own form was sent %d times", n)
			}
			if n := fs.providerPosts.Load(); n != c.typed {
				t.Fatalf("the provider's form was sent %d times, want %d", n, c.typed)
			}
		})
	}
}

func TestOAuthRequest(t *testing.T) {
	for _, c := range []struct{ url, host, id string }{
		{"https://www.linkedin.com/oauth/v2/authorization?response_type=code&client_id=abc&redirect_uri=https://secure-v2.gupy.io/candidates/linkedin/callback&scope=x", "secure-v2.gupy.io", "abc"},
		{"https://www.linkedin.com/uas/login?session_redirect=%2Foauth%2Fv2%2Flogin-success%3Fclient_id%3Dabc%26redirect_uri%3Dhttps%253A%252F%252Fsecure-v2.gupy.io%252Fcb", "secure-v2.gupy.io", "abc"},
		{"https://www.linkedin.com/feed/", "", ""},
	} {
		req, ok := oauthRequest(c.url)
		if ok != (c.host != "") || req.host != c.host || req.clientID != c.id {
			t.Errorf("%s: %+v %v", c.url, req, ok)
		}
	}
	for text, host := range map[string]string{
		"A Gupy gostaria de: ... Cancelar Permitir Redirecionaremos você ao https://secure-v2.gupy.io Política": "secure-v2.gupy.io",
		"Cancel Allow We'll redirect you to https://example.com.":                                               "example.com",
		"Allow access": "",
	} {
		req, ok := redirectNamed(text)
		if ok != (host != "") || req.host != host {
			t.Errorf("%q: %+v %v", text, req, ok)
		}
	}
	s := &SSO{Provider: "LinkedIn", Client: regexp.MustCompile(`(^|\.)gupy\.io$`)}
	if s.refuse(oauthReq{host: "secure-v2.gupy.io"}) != "" || s.refuse(oauthReq{host: "gupy.io.evil.example"}) == "" {
		t.Fatal("client check")
	}
}

func TestSSOFailedText(t *testing.T) {
	for text, want := range map[string]bool{
		`Não foi possível se autenticar com LinkedIn porque "Invalid credentials".`: true,
		`Could not authenticate you from LinkedIn because "Csrf detected".`:         true,
		`Login com LinkedIn`: false,
		`Você precisa se conectar ou se cadastrar antes de continuar.`: false,
	} {
		if got := ssoFailed.MatchString(text); got != want {
			t.Errorf("ssoFailed(%q) = %v, want %v", text, got, want)
		}
	}
	if !linkedInButton.MatchString("Login com LinkedIn") || linkedInButton.MatchString("LinkedIn") {
		t.Error("linkedInButton must need the verb")
	}
}
