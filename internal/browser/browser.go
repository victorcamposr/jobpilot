// Package browser launches the browser jobpilot drives: the user's own Edge or
// Chrome binary on a private profile directory inside JOBPILOT_HOME.
//
// It runs headless by default (the new headless mode), with a normal desktop
// window size and the browser's own user agent: no device emulation, no
// fingerprint spoofing, no stealth plugins. Only one browser runs at a time,
// guarded by a lock file next to the profile.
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
)

// Window size of the browser: a common laptop screen.
const (
	WindowWidth  = 1440
	WindowHeight = 900
)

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
	Home    string // JOBPILOT_HOME; the profile is Home/browser
	Visible bool   // show the window (only when the user asks)
	Bin     string // browser binary; empty means Find(Home)
	// ProfileDir overrides Home/browser (tests use a throwaway one).
	ProfileDir string
}

// Browser is a running browser and the lock that keeps it alone.
type Browser struct {
	*rod.Browser
	launcher *launcher.Launcher
	lock     *Lock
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
	if o.Visible {
		l = l.Headless(false)
	} else {
		l = l.HeadlessNew(true)
	}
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
	return &Browser{Browser: b, launcher: l, lock: lock}, nil
}

// NewPage opens a blank tab.
func (b *Browser) NewPage() (*rod.Page, error) {
	return b.Page(protoTarget())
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
