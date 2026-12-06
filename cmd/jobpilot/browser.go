package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/victorcamposr/jobpilot/internal/apply"
	"github.com/victorcamposr/jobpilot/internal/browser"
	"github.com/victorcamposr/jobpilot/internal/guard"
	"github.com/victorcamposr/jobpilot/internal/store"
)

func cmdBrowser(ctx context.Context, args []string, out io.Writer) error {
	if len(args) == 0 {
		return fmt.Errorf("browser import|check: %w", errUsage)
	}
	switch args[0] {
	case "import":
		return cmdBrowserImport(ctx, args[1:], out)
	case "check":
		return cmdBrowserCheck(ctx, args[1:], out)
	}
	return fmt.Errorf("unknown browser command %q: use import or check", args[0])
}

func cmdBrowserImport(_ context.Context, args []string, out io.Writer) error {
	fs := newFlags("browser import")
	from := fs.String("from", "edge", "browser to copy the sessions from: edge or chrome")
	prof := fs.String("profile", "Default", "profile folder of the source browser")
	if err := fs.Parse(args); err != nil {
		return err
	}
	dir, err := home()
	if err != nil {
		return err
	}
	dst := browser.ProfileDir(dir)
	// jobpilot's own browser must not be running on the destination.
	lock, err := browser.AcquireLock(dst + ".lock")
	if err != nil {
		return err
	}
	defer lock.Release()
	copied, err := browser.Import(browser.ImportOptions{From: browser.Kind(*from), Profile: *prof, DstDir: dst})
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "copied %d parts of %s profile %q into %s:\n  %s\n", len(copied), *from, *prof, dst, strings.Join(copied, "\n  "))
	fmt.Fprintln(out, "next: jobpilot browser check")
	return nil
}

// site is one place the session check visits.
type site struct {
	name string
	url  string
	// in matches the final URL of a signed-in visit.
	in *regexp.Regexp
	// out matches the final URL of a signed-out visit (besides login walls).
	out *regexp.Regexp
	// outText matches the top of a page that stays on the same URL signed
	// out (Gupy shows its public home with an "Entrar" button).
	outText *regexp.Regexp
}

var sites = []site{
	{"linkedin", "https://www.linkedin.com/feed/", regexp.MustCompile(`linkedin\.com/feed`), regexp.MustCompile(`linkedin\.com/(login|authwall|signup|uas/)|linkedin\.com/?$`), nil},
	{"gupy", "https://portal.gupy.io/applications", regexp.MustCompile(`portal\.gupy\.io/(applications|my-applications|profile|curriculum)`), regexp.MustCompile(`login\.gupy\.io|/signin|/login`),
		regexp.MustCompile(`(?i)cadastrar cv gr[aá]tis`)},
	{"indeed", "https://secure.indeed.com/settings/account", regexp.MustCompile(`secure\.indeed\.com/settings`), regexp.MustCompile(`/auth|/account/login`), nil},
	{"glassdoor", "https://www.glassdoor.com.br/member/profile/index.htm", regexp.MustCompile(`glassdoor\.[a-z.]+/member/`), regexp.MustCompile(`/profile/login|/index\.htm$|/Job/|/member/home`), nil},
	{"catho", "https://www.catho.com.br/area-candidato/", regexp.MustCompile(`catho\.com\.br/area-candidato`), regexp.MustCompile(`/signin|/login|seguro\.catho|catho\.com\.br/?$`), nil},
	{"infojobs", "https://www.infojobs.com.br/candidate/", regexp.MustCompile(`infojobs\.com\.br/candidate`), regexp.MustCompile(`login|acesso`), nil},
	{"programathor", "https://programathor.com.br/users/edit", regexp.MustCompile(`programathor\.com\.br/users/edit`), regexp.MustCompile(`sign_in`), nil},
	{"geekhunter", "https://www.geekhunter.com.br/candidates/dashboard", regexp.MustCompile(`geekhunter\.com\.br/(candidates?|app)/`), regexp.MustCompile(`login|sign_in|cadastro`), nil},
	{"outlook", "https://outlook.live.com/mail/0/", regexp.MustCompile(`outlook\.live\.com/mail`), regexp.MustCompile(`login\.live\.com|microsoft\.com/.*outlook|outlook\.live\.com/owa/?$`), nil},
}

// Session states reported by the check.
const (
	sessionIn        = "logged-in"
	sessionOut       = "logged-out"
	sessionChallenge = "challenge"
	sessionUnknown   = "unknown"
	sessionError     = "error"
)

func classify(st site, snap guard.Snapshot) (string, string) {
	if c, ok := guard.DetectChallenge(snap); ok {
		return sessionChallenge, c.Reason
	}
	if c, ok := guard.LoginWall(snap); ok {
		return sessionOut, c.Reason
	}
	final := snap.URL
	if st.out != nil && st.out.MatchString(final) {
		return sessionOut, "redirected to " + shortURL(final)
	}
	if st.outText != nil {
		head := snap.Text
		if len(head) > 1500 {
			head = head[:1500]
		}
		if m := st.outText.FindString(head); m != "" {
			return sessionOut, "page shows " + strings.ToLower(m)
		}
	}
	if st.in.MatchString(final) {
		return sessionIn, shortURL(final)
	}
	return sessionUnknown, "ended on " + shortURL(final)
}

func shortURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	return u.Host + u.Path
}

func cmdBrowserCheck(ctx context.Context, args []string, out io.Writer) error {
	fs := newFlags("browser check")
	browserMode := browserFlags(fs)
	only := fs.String("site", "", "check one site: "+siteNames())
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *only != "" && !knownSite(*only) {
		return fmt.Errorf("unknown site %q: %s", *only, siteNames())
	}
	dir, err := home()
	if err != nil {
		return err
	}
	st, err := store.Open(ctx, dbPath(dir))
	if err != nil {
		return err
	}
	defer st.Close()
	settings, err := guard.LoadSettings(settingsPath(dir))
	if err != nil {
		return err
	}
	g := &guard.Guard{Settings: settings, Store: st}
	pacer := guard.NewPacer(settings.Pacing)

	m, err := browserMode()
	if err != nil {
		return err
	}
	b, err := browser.Launch(ctx, browser.Options{Home: dir, Mode: m})
	if err != nil {
		return err
	}
	defer b.Close()

	// One line per site as soon as it is checked: fixed columns.
	const row = "%-13s %-11s %s\n"
	fmt.Fprintf(out, row, "SITE", "SESSION", "DETAIL")
	checked := 0
	for _, s := range sites {
		if *only != "" && s.name != *only {
			continue
		}
		if checked > 0 {
			if err := pacer.Field(ctx); err != nil {
				return err
			}
		}
		checked++
		state, detail := checkSite(ctx, b, s)
		if state == sessionChallenge {
			until, err := g.Trip(context.WithoutCancel(ctx), s.name, guard.Challenge{Kind: "session_check", Reason: detail})
			if err == nil {
				detail += "; paused until " + until.Format("2006-01-02 15:04")
			}
		}
		fmt.Fprintf(out, row, s.name, state, detail)
	}
	return nil
}

// browserFlags adds --visible and --headless; the browser window is off the
// screen unless one of them is given.
func browserFlags(fs *flag.FlagSet) func() (browser.Mode, error) {
	visible := fs.Bool("visible", false, "show the browser window on the screen")
	headless := fs.Bool("headless", false, "run the browser headless (several job boards block it)")
	return func() (browser.Mode, error) { return browser.ModeOf(*visible, *headless) }
}

func knownSite(name string) bool {
	for _, s := range sites {
		if s.name == name {
			return true
		}
	}
	return false
}

func siteNames() string {
	var n []string
	for _, s := range sites {
		n = append(n, s.name)
	}
	return strings.Join(n, ", ")
}

func checkSite(ctx context.Context, b *browser.Browser, s site) (string, string) {
	page, err := b.NewPage()
	if err != nil {
		return sessionError, err.Error()
	}
	defer page.Close()
	p := page.Context(ctx).Timeout(40 * time.Second)
	if err := p.Navigate(s.url); err != nil {
		return sessionError, err.Error()
	}
	_ = p.WaitLoad()
	// Single-page apps redirect after load.
	_ = page.Context(ctx).Timeout(8*time.Second).WaitDOMStable(time.Second, 0)
	_ = guard.Sleep(ctx, 2*time.Second)
	snap, err := apply.Snapshot(page)
	if err != nil {
		if errors.Is(err, context.Canceled) {
			return sessionError, "cancelled"
		}
		return sessionError, err.Error()
	}
	return classify(s, snap)
}
