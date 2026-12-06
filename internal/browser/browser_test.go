package browser

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/go-rod/rod"
)

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestImport(t *testing.T) {
	src := t.TempDir()
	write(t, filepath.Join(src, "Local State"), `{"os_crypt":{"encrypted_key":"x"}}`)
	prof := filepath.Join(src, "Profile 1")
	write(t, filepath.Join(prof, "Network", "Cookies"), "cookies")
	write(t, filepath.Join(prof, "Login Data"), "logins")
	write(t, filepath.Join(prof, "Preferences"), "{}")
	write(t, filepath.Join(prof, "Local Storage", "leveldb", "000003.log"), "ls")
	write(t, filepath.Join(prof, "Local Storage", "leveldb", "LOCK"), "")
	write(t, filepath.Join(prof, "IndexedDB", "https_x.indexeddb.leveldb", "CURRENT"), "idb")
	write(t, filepath.Join(prof, "Cache", "data_0"), "cache is not copied")
	dst := filepath.Join(t.TempDir(), "browser")

	notRunning := func(Kind) (bool, error) { return false, nil }
	running := func(Kind) (bool, error) { return true, nil }

	if _, err := Import(ImportOptions{From: Edge, Profile: "Profile 1", SrcDir: src, DstDir: dst, Running: running}); !errors.Is(err, ErrBrowserRunning) {
		t.Fatalf("running browser: err = %v", err)
	}
	if _, err := os.Stat(dst); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("import touched the destination while the browser was running")
	}
	if _, err := Import(ImportOptions{From: Edge, Profile: "Nope", SrcDir: src, DstDir: dst, Running: notRunning}); err == nil {
		t.Fatal("missing profile accepted")
	}
	if _, err := Import(ImportOptions{From: Edge, Profile: `..\x`, SrcDir: src, DstDir: dst, Running: notRunning}); err == nil {
		t.Fatal("path in profile name accepted")
	}

	copied, err := Import(ImportOptions{From: Chrome, Profile: "Profile 1", SrcDir: src, DstDir: dst, Running: notRunning})
	if err != nil {
		t.Fatal(err)
	}
	want := "Local State,Network/Cookies,Login Data,Preferences,Local Storage,IndexedDB"
	if got := strings.Join(copied, ","); got != want {
		t.Fatalf("copied %s, want %s", got, want)
	}
	for _, p := range []string{"Local State", "Default/Network/Cookies", "Default/Login Data", "Default/Local Storage/leveldb/000003.log", "Default/IndexedDB/https_x.indexeddb.leveldb/CURRENT"} {
		if _, err := os.Stat(filepath.Join(dst, filepath.FromSlash(p))); err != nil {
			t.Errorf("missing %s", p)
		}
	}
	for _, p := range []string{"Default/Cache", "Default/Local Storage/leveldb/LOCK"} {
		if _, err := os.Stat(filepath.Join(dst, filepath.FromSlash(p))); err == nil {
			t.Errorf("%s copied", p)
		}
	}
	kind, _ := os.ReadFile(filepath.Join(dst, kindFile))
	if strings.TrimSpace(string(kind)) != "chrome" {
		t.Fatalf("kind file = %q", kind)
	}
}

func TestLock(t *testing.T) {
	p := filepath.Join(t.TempDir(), "browser.lock")
	l, err := AcquireLock(p)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := AcquireLock(p); !errors.Is(err, ErrLocked) {
		t.Fatalf("second lock: %v", err)
	}
	l.Release()
	l2, err := AcquireLock(p)
	if err != nil {
		t.Fatalf("after release: %v", err)
	}
	l2.Release()

	// A lock left by a dead process is taken over.
	write(t, p, "999999999\n")
	l3, err := AcquireLock(p)
	if err != nil {
		t.Fatalf("stale lock: %v", err)
	}
	l3.Release()
}

// TestLaunchHeadless starts the real browser when one is installed.
func TestLaunchHeadless(t *testing.T) {
	if testing.Short() {
		t.Skip("short")
	}
	bin, err := Find("")
	if err != nil {
		t.Skip("no browser:", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	dir := filepath.Join(t.TempDir(), "browser")
	b, err := Launch(ctx, Options{Bin: bin, ProfileDir: dir, Mode: Headless})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Launch(ctx, Options{Bin: bin, ProfileDir: dir, Mode: Headless}); !errors.Is(err, ErrLocked) {
		t.Fatalf("second browser on the same profile: %v", err)
	}
	p, err := b.NewPage()
	if err != nil {
		b.Close()
		t.Fatal(err)
	}
	ua := p.MustEval(`() => navigator.userAgent`).String()
	w := p.MustEval(`() => window.innerWidth`).Int()
	if err := b.Close(); err != nil {
		t.Logf("close: %v", err)
	}
	if strings.Contains(ua, "Macintosh") && !strings.Contains(bin, "Applications") {
		t.Fatalf("user agent was replaced: %s", ua)
	}
	if w < 1000 {
		t.Fatalf("viewport width %d, want a desktop window", w)
	}
	if _, err := os.Stat(dir); err != nil {
		t.Fatalf("profile dir removed on close: %v", err)
	}
	if _, err := os.Stat(dir + ".lock"); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("lock not released")
	}
}

// TestLaunchOffscreen starts the headed browser off the screen and checks,
// through the window manager, that none of its windows reaches a monitor and
// that the user agent does not say headless.
func TestLaunchOffscreen(t *testing.T) {
	if testing.Short() || runtime.GOOS != "windows" {
		t.Skip("needs the Windows desktop")
	}
	bin, err := Find("")
	if err != nil {
		t.Skip("no browser:", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	b, err := Launch(ctx, Options{Bin: bin, ProfileDir: filepath.Join(t.TempDir(), "browser")})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	var pages []*rod.Page
	for i := 0; i < 2; i++ {
		p, err := b.NewPage()
		if err != nil {
			t.Fatal(err)
		}
		pages = append(pages, p)
	}
	ua := pages[0].MustEval(`() => navigator.userAgent`).String()
	if strings.Contains(ua, "Headless") {
		t.Fatalf("headed browser reports a headless user agent: %s", ua)
	}
	for _, p := range pages {
		if vis := p.MustEval(`() => document.visibilityState`).String(); vis != "visible" {
			t.Errorf("visibilityState = %s, want visible (not throttled)", vis)
		}
	}
	if b.HasFocus() {
		t.Error("the browser took the keyboard focus")
	}
	all, err := b.Windows()
	if err != nil {
		t.Fatal(err)
	}
	if len(all) == 0 {
		t.Fatal("no browser window found")
	}
	on, err := b.OnScreen()
	if err != nil {
		t.Fatal(err)
	}
	if len(on) > 0 {
		t.Fatalf("windows on the screen: %v (all: %v)", on, all)
	}
	t.Logf("windows: %v", all)
}
