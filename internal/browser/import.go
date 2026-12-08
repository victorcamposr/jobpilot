package browser

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// UserDataDir returns the default user data directory of a browser family.
func UserDataDir(k Kind) (string, error) {
	switch runtime.GOOS {
	case "windows":
		base := os.Getenv("LocalAppData")
		if base == "" {
			return "", errors.New("LocalAppData is not set")
		}
		if k == Edge {
			return filepath.Join(base, `Microsoft\Edge\User Data`), nil
		}
		return filepath.Join(base, `Google\Chrome\User Data`), nil
	case "darwin":
		h, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		if k == Edge {
			return filepath.Join(h, "Library/Application Support/Microsoft Edge"), nil
		}
		return filepath.Join(h, "Library/Application Support/Google/Chrome"), nil
	default:
		h, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		if k == Edge {
			return filepath.Join(h, ".config/microsoft-edge"), nil
		}
		return filepath.Join(h, ".config/google-chrome"), nil
	}
}

// processNames are the executable names checked by Running.
func processNames(k Kind) []string {
	switch runtime.GOOS {
	case "windows":
		if k == Edge {
			return []string{"msedge.exe"}
		}
		return []string{"chrome.exe"}
	case "darwin":
		if k == Edge {
			return []string{"Microsoft Edge"}
		}
		return []string{"Google Chrome"}
	default:
		if k == Edge {
			return []string{"msedge", "microsoft-edge"}
		}
		return []string{"chrome", "google-chrome"}
	}
}

// Running reports whether any process of the browser family is running.
// jobpilot's own headless browser counts too: close it before importing.
func Running(k Kind) (bool, error) {
	for _, name := range processNames(k) {
		var out []byte
		var err error
		if runtime.GOOS == "windows" {
			out, err = exec.Command("tasklist", "/FI", "IMAGENAME eq "+name, "/NH", "/FO", "CSV").Output()
			if err != nil {
				return false, fmt.Errorf("tasklist: %w", err)
			}
			if strings.Contains(strings.ToLower(string(out)), `"`+strings.ToLower(name)+`"`) {
				return true, nil
			}
			continue
		}
		out, err = exec.Command("pgrep", "-x", name).Output()
		if err == nil && len(strings.TrimSpace(string(out))) > 0 {
			return true, nil
		}
	}
	return false, nil
}

// profileParts are the files and folders of a browser profile that hold the
// sessions: cookies (new and old location), saved logins, autofill, site
// storage and preferences.
var profileParts = []string{
	"Network/Cookies",
	"Network/Cookies-journal",
	"Cookies",
	"Cookies-journal",
	"Login Data",
	"Login Data-journal",
	"Login Data For Account",
	"Web Data",
	"Web Data-journal",
	"Preferences",
	"Secure Preferences",
	"Local Storage",
	"Session Storage",
	"IndexedDB",
}

// ImportOptions configures Import.
type ImportOptions struct {
	From    Kind
	Profile string // profile folder in the source, "Default" when empty
	// SrcDir overrides the source user data dir (tests).
	SrcDir string
	// DstDir is the jobpilot browser profile (Home/browser).
	DstDir string
	// Running overrides the running-browser check (tests).
	Running func(Kind) (bool, error)
}

// ErrBrowserRunning is returned when the source browser is open: its files
// are locked and a copy of a live database can be torn.
var ErrBrowserRunning = errors.New("is running; close every window (and background apps, such as Edge startup boost) and try again")

// Import copies the session parts of a browser profile into the jobpilot
// profile. The copy lands in the "Default" profile of the destination, next
// to the source's Local State, which holds the cookie encryption key.
func Import(o ImportOptions) ([]string, error) {
	if o.From != Edge && o.From != Chrome {
		return nil, fmt.Errorf("unknown browser %q: use edge or chrome", o.From)
	}
	if o.Profile == "" {
		o.Profile = "Default"
	}
	if strings.ContainsAny(o.Profile, `/\`) || o.Profile == ".." {
		return nil, fmt.Errorf("bad profile name %q", o.Profile)
	}
	running := o.Running
	if running == nil {
		running = Running
	}
	if on, err := running(o.From); err != nil {
		return nil, err
	} else if on {
		return nil, fmt.Errorf("%s %w", o.From, ErrBrowserRunning)
	}
	src := o.SrcDir
	if src == "" {
		var err error
		if src, err = UserDataDir(o.From); err != nil {
			return nil, err
		}
	}
	srcProfile := filepath.Join(src, o.Profile)
	if st, err := os.Stat(srcProfile); err != nil || !st.IsDir() {
		return nil, fmt.Errorf("profile %q not found in %s", o.Profile, src)
	}
	if o.DstDir == "" {
		return nil, errors.New("destination is required")
	}
	dstProfile := filepath.Join(o.DstDir, "Default")
	if err := os.MkdirAll(dstProfile, 0o700); err != nil {
		return nil, err
	}

	var copied []string
	if err := copyFile(filepath.Join(src, "Local State"), filepath.Join(o.DstDir, "Local State")); err != nil {
		return nil, fmt.Errorf("copy Local State: %w", err)
	}
	copied = append(copied, "Local State")
	for _, part := range profileParts {
		from := filepath.Join(srcProfile, filepath.FromSlash(part))
		st, err := os.Stat(from)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return copied, err
		}
		to := filepath.Join(dstProfile, filepath.FromSlash(part))
		if st.IsDir() {
			if err := os.RemoveAll(to); err != nil {
				return copied, err
			}
			err = copyDir(from, to)
		} else {
			err = copyFile(from, to)
		}
		if err != nil {
			return copied, fmt.Errorf("%s: %w", part, err)
		}
		copied = append(copied, part)
	}
	if err := os.WriteFile(filepath.Join(o.DstDir, kindFile), []byte(string(o.From)+"\n"), 0o600); err != nil {
		return copied, err
	}
	return copied, nil
}

func copyFile(from, to string) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	if err := os.MkdirAll(filepath.Dir(to), 0o700); err != nil {
		return err
	}
	out, err := os.OpenFile(to, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

func copyDir(from, to string) error {
	return filepath.WalkDir(from, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(from, p)
		if err != nil {
			return err
		}
		target := filepath.Join(to, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o700)
		}
		if !d.Type().IsRegular() {
			return nil
		}
		// LOCK files of LevelDB folders are recreated by the browser.
		if d.Name() == "LOCK" {
			return nil
		}
		return copyFile(p, target)
	})
}
