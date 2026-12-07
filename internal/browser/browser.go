// Package browser launches the browser jobpilot drives: the user's own Edge or
// Chrome binary on a private profile directory inside JOBPILOT_HOME.
//
// By default it runs the real, headed browser with its window placed off the
// screen: nothing shows up on the user's desktop, and the sites see the same
// browser the user would run (a headless browser announces itself in its user
// agent, and several job boards block it). The browser keeps its own user
// agent: no device emulation, no fingerprint spoofing, no stealth plugins.
// Only one browser runs at a time, guarded by a lock file next to the profile.
package browser

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/launcher"
	"github.com/go-rod/rod/lib/proto"
)

// Window size of the browser: a common laptop screen.
const (
	WindowWidth  = 1366
	WindowHeight = 900
)

// OffscreenX and OffscreenY place the window far outside every monitor.
const (
	OffscreenX = -32000
	OffscreenY = -32000
)

// Mode is how the browser window is shown.
type Mode int

const (
	// Offscreen is the headed browser with its window outside the screen.
	Offscreen Mode = iota
	// Visible is the headed browser at a normal position (the user watches).
	Visible
	// Headless is the headless browser (opt-in: several boards block it).
	Headless
)

func (m Mode) String() string {
	switch m {
	case Visible:
		return "visible"
	case Headless:
		return "headless"
	}
	return "offscreen"
}

// ModeOf picks the mode from the --visible and --headless flags.
func ModeOf(visible, headless bool) (Mode, error) {
	switch {
	case visible && headless:
		return 0, errors.New("--visible and --headless exclude each other")
	case visible:
		return Visible, nil
	case headless:
		return Headless, nil
	}
	return Offscreen, nil
}

// Kind names a browser family.
type Kind string

const (
	Edge   Kind = "edge"
	Chrome Kind = "chrome"
)

// ProfileDir returns the private browser profile directory inside home.
func ProfileDir(home string) string { return filepath.Join(home, "browser") }

// kindFile records which browser the profile was imported from: cookies are
// encrypted with a key only that browser can read, so the engine launches the
// same one.
const kindFile = "jobpilot-browser.txt"

// candidates lists the usual install paths of each browser per OS.
func candidates(k Kind) []string {
	switch runtime.GOOS {
	case "windows":
		pf := []string{os.Getenv("ProgramFiles(x86)"), os.Getenv("ProgramFiles"), os.Getenv("LocalAppData")}
		var out []string
		for _, base := range pf {
			if base == "" {
				continue
			}
			switch k {
			case Edge:
				out = append(out, filepath.Join(base, `Microsoft\Edge\Application\msedge.exe`))
			case Chrome:
				out = append(out, filepath.Join(base, `Google\Chrome\Application\chrome.exe`))
			}
		}
		if k == Edge {
			out = append(out, `C:\Program Files (x86)\Microsoft\Edge\Application\msedge.exe`)
		}
		return out
	case "darwin":
		if k == Edge {
			return []string{"/Applications/Microsoft Edge.app/Contents/MacOS/Microsoft Edge"}
		}
		return []string{"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome"}
	default:
		if k == Edge {
			return []string{"microsoft-edge", "microsoft-edge-stable", "/usr/bin/microsoft-edge"}
		}
		return []string{"google-chrome", "google-chrome-stable", "chromium", "chromium-browser", "/usr/bin/google-chrome"}
	}
}

// ErrNoBrowser is returned when neither Edge nor Chrome is found.
var ErrNoBrowser = errors.New("no Edge or Chrome found; set JOBPILOT_BROWSER to the browser binary")

// FindKind returns the binary of one browser family.
func FindKind(k Kind) (string, error) {
	for _, c := range candidates(k) {
		if filepath.IsAbs(c) {
			if st, err := os.Stat(c); err == nil && !st.IsDir() {
				return c, nil
			}
			continue
		}
		if p, err := exec.LookPath(c); err == nil {
			return p, nil
		}
	}
	return "", fmt.Errorf("%s: %w", k, ErrNoBrowser)
}

// Find returns the browser binary: JOBPILOT_BROWSER, else the browser the
// profile in home was imported from, else Edge, else Chrome.
func Find(home string) (string, error) {
	if b := os.Getenv("JOBPILOT_BROWSER"); b != "" {
		if _, err := os.Stat(b); err != nil {
			return "", fmt.Errorf("JOBPILOT_BROWSER: %w", err)
		}
		return b, nil
	}
	order := []Kind{Edge, Chrome}
	if home != "" {
		if data, err := os.ReadFile(filepath.Join(ProfileDir(home), kindFile)); err == nil {
			if Kind(strings.TrimSpace(string(data))) == Chrome {
				order = []Kind{Chrome, Edge}
			}
		}
	}
	for _, k := range order {
		if p, err := FindKind(k); err == nil {
			return p, nil
		}
	}
	return "", ErrNoBrowser
}

// Options configures Launch.
type Options struct {
	Home string // JOBPILOT_HOME; the profile is Home/browser
	Mode Mode   // Offscreen unless the user asks otherwise
	Bin  string // browser binary; empty means Find(Home)
	// ProfileDir overrides Home/browser (tests use a throwaway one).
	ProfileDir string
}

// Browser is a running browser and the lock that keeps it alone.
type Browser struct {
	*rod.Browser
	launcher *launcher.Launcher
	lock     *Lock
	mode     Mode
}

// Launch starts the browser. Close it when done.
func Launch(ctx context.Context, o Options) (*Browser, error) {
	dir := o.ProfileDir
	if dir == "" {
		dir = ProfileDir(o.Home)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	bin := o.Bin
	if bin == "" {
		var err error
		if bin, err = Find(o.Home); err != nil {
			return nil, err
		}
	}
	lock, err := AcquireLock(filepath.Join(filepath.Dir(dir), filepath.Base(dir)+".lock"))
	if err != nil {
		return nil, err
	}

	l := launcher.New().
		Bin(bin).
		UserDataDir(dir).
		Leakless(false). // the helper binary trips antivirus on Windows; Close kills the browser
		Set("window-size", fmt.Sprintf("%d,%d", WindowWidth, WindowHeight)).
		Delete("use-mock-keychain") // the real keychain decrypts imported cookies on macOS
	switch o.Mode {
	case Headless:
		l = l.HeadlessNew(true)
	case Visible:
		l = l.Headless(false)
	default:
		l = l.Headless(false).
			Set("window-position", fmt.Sprintf("%d,%d", OffscreenX, OffscreenY))
	}
	// A window nobody looks at must not be throttled like a background tab.
	l = l.Set("disable-background-timer-throttling").
		Set("disable-renderer-backgrounding").
		Set("disable-backgrounding-occluded-windows")
	if runtime.GOOS == "linux" && os.Getuid() == 0 {
		l = l.NoSandbox(true) // CI containers run as root
	}
	u, err := l.Context(ctx).Launch()
	if err != nil {
		lock.Release()
		return nil, fmt.Errorf("launch %s: %w", filepath.Base(bin), err)
	}
	// No default device: rod would otherwise emulate a fixed laptop with a
	// fixed (and different) user agent on every page.
	b := rod.New().ControlURL(u).Context(ctx).NoDefaultDevice()
	if err := b.Connect(); err != nil {
		l.Kill()
		lock.Release()
		return nil, err
	}
	br := &Browser{Browser: b, launcher: l, lock: lock, mode: o.Mode}
	// One blank window stays open while the browser runs: closing the last
	// window ends the browsing session, and with it the session cookies a
	// sign-in just set.
	if _, err := br.NewPage(); err != nil {
		br.Close()
		return nil, fmt.Errorf("open the first window: %w", err)
	}
	return br, nil
}

// PID is the process id of the browser.
func (b *Browser) PID() int { return b.launcher.PID() }

// Mode is how the browser was launched.
func (b *Browser) Mode() Mode { return b.mode }

// NewPage opens a blank tab. Off-screen, its window is moved off the screen
// again, in case the browser placed a new window where it can be seen.
func (b *Browser) NewPage() (*rod.Page, error) {
	p, err := b.Page(protoTarget())
	if err != nil {
		return nil, err
	}
	// Passkey and security key requests go to the CDP virtual
	// authenticator (none is added, so they fail) instead of the system's
	// Windows Hello dialog, which would show up on the user's screen.
	if err := (proto.WebAuthnEnable{}).Call(p); err != nil {
		_ = p.Close()
		return nil, fmt.Errorf("turn off the passkey dialog: %w", err)
	}
	if b.mode == Offscreen {
		if err := b.keepOffscreen(p); err != nil {
			_ = p.Close()
			return nil, err
		}
	}
	return p, nil
}

// keepOffscreen moves the window of a page outside the screen.
func (b *Browser) keepOffscreen(p *rod.Page) error {
	w, err := proto.BrowserGetWindowForTarget{TargetID: p.TargetID}.Call(b)
	if err != nil {
		return fmt.Errorf("window of the new tab: %w", err)
	}
	if w.Bounds != nil && w.Bounds.Left != nil && w.Bounds.Top != nil && *w.Bounds.Left <= OffscreenX/2 && *w.Bounds.Top <= OffscreenY/2 {
		return nil
	}
	x, y, wd, ht := OffscreenX, OffscreenY, WindowWidth, WindowHeight
	if w.Bounds != nil && w.Bounds.WindowState != proto.BrowserWindowStateNormal && w.Bounds.WindowState != "" {
		if err := (proto.BrowserSetWindowBounds{WindowID: w.WindowID, Bounds: &proto.BrowserBounds{WindowState: proto.BrowserWindowStateNormal}}).Call(b); err != nil {
			return err
		}
	}
	return proto.BrowserSetWindowBounds{WindowID: w.WindowID, Bounds: &proto.BrowserBounds{Left: &x, Top: &y, Width: &wd, Height: &ht}}.Call(b)
}

// Close shuts the browser down and releases the lock.
func (b *Browser) Close() error {
	// A graceful close flushes cookies and storage to the profile. Never call
	// launcher.Cleanup: it deletes the user data dir.
	err := b.Browser.Close()
	pid := b.launcher.PID()
	deadline := time.Now().Add(10 * time.Second)
	for pid != 0 && processAlive(pid) && time.Now().Before(deadline) {
		time.Sleep(100 * time.Millisecond)
	}
	if pid != 0 && processAlive(pid) {
		b.launcher.Kill()
	}
	b.lock.Release()
	return err
}
