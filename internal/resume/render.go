package resume

import (
	"bytes"
	"context"
	"embed"
	"errors"
	"fmt"
	"html/template"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

//go:embed templates/resume.html.tmpl
var templateFS embed.FS

var htmlTmpl = template.Must(template.New("resume.html.tmpl").Funcs(template.FuncMap{
	"join":     strings.Join,
	"sentence": sentence,
}).ParseFS(templateFS, "templates/resume.html.tmpl"))

// Labels are the section headings and fixed words of one language.
type Labels struct {
	Summary, Skills, Experience, Projects, Education, Languages, Studying string
}

func (d *Doc) labels() Labels {
	t := labels[d.Lang]
	return Labels{t.summary, t.skills, t.experience, t.projects, t.education, t.languages, t.studying}
}

// sentence ends a text with a period unless it already ends a sentence.
func sentence(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return s
	}
	// Profile lines may start in lower case ("suporte N1/N2").
	if r, n := utf8.DecodeRuneInString(s); unicode.IsLower(r) {
		s = string(unicode.ToUpper(r)) + s[n:]
	}
	if strings.HasSuffix(s, ".") || strings.HasSuffix(s, "!") || strings.HasSuffix(s, "?") {
		return s
	}
	return s + "."
}

// RenderHTML renders the resume as a one-column HTML page: standard
// headings, dates next to each role, contact in the body, no tables and no
// images, so the printed PDF reads cleanly in an ATS.
func RenderHTML(d *Doc) ([]byte, error) {
	lang := "en"
	if d.Lang == PT {
		lang = "pt-BR"
	}
	var b bytes.Buffer
	err := htmlTmpl.Execute(&b, struct {
		Doc      *Doc
		L        Labels
		HTMLLang string
	}{d, d.labels(), lang})
	return b.Bytes(), err
}

// ErrNoBrowser means no Chrome, Chromium or Edge was found.
var ErrNoBrowser = errors.New("no Chrome, Chromium or Edge found; set JOBPILOT_BROWSER to its path")

// FindBrowser returns the browser used to print PDFs: JOBPILOT_BROWSER, else
// the usual install paths of Chrome, Chromium and Edge.
func FindBrowser() (string, error) {
	if p := os.Getenv("JOBPILOT_BROWSER"); p != "" {
		if _, err := os.Stat(p); err != nil {
			return "", fmt.Errorf("JOBPILOT_BROWSER: %w", err)
		}
		return p, nil
	}
	var candidates []string
	switch runtime.GOOS {
	case "windows":
		for _, env := range []string{"ProgramFiles", "ProgramFiles(x86)", "LocalAppData"} {
			base := os.Getenv(env)
			if base == "" {
				continue
			}
			candidates = append(candidates,
				filepath.Join(base, "Google", "Chrome", "Application", "chrome.exe"),
				filepath.Join(base, "Microsoft", "Edge", "Application", "msedge.exe"),
				filepath.Join(base, "Chromium", "Application", "chrome.exe"))
		}
	case "darwin":
		candidates = []string{
			"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
			"/Applications/Chromium.app/Contents/MacOS/Chromium",
			"/Applications/Microsoft Edge.app/Contents/MacOS/Microsoft Edge",
		}
	default:
		for _, name := range []string{"google-chrome", "google-chrome-stable", "chromium", "chromium-browser", "microsoft-edge", "microsoft-edge-stable"} {
			if p, err := exec.LookPath(name); err == nil {
				candidates = append(candidates, p)
			}
		}
	}
	for _, c := range candidates {
		if fi, err := os.Stat(c); err == nil && !fi.IsDir() {
			return c, nil
		}
	}
	return "", ErrNoBrowser
}

// PrintPDF prints an HTML file to PDF with a headless browser. The browser
// runs on a throwaway profile, so it never touches the user's open windows.
func PrintPDF(ctx context.Context, browser, htmlPath, pdfPath string) error {
	abs, err := filepath.Abs(htmlPath)
	if err != nil {
		return err
	}
	out, err := filepath.Abs(pdfPath)
	if err != nil {
		return err
	}
	profileDir, err := os.MkdirTemp("", "jobpilot-print-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(profileDir)
	_ = os.Remove(out)

	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	args := []string{
		"--headless=new",
		"--disable-gpu",
		"--no-first-run",
		"--no-default-browser-check",
		"--disable-extensions",
		"--user-data-dir=" + profileDir,
		"--no-pdf-header-footer",
		"--print-to-pdf-no-header",
		"--print-to-pdf=" + out,
	}
	// CI containers and Ubuntu's AppArmor block Chrome's sandbox.
	if runtime.GOOS == "linux" && (os.Getenv("CI") != "" || os.Geteuid() == 0) {
		args = append(args, "--no-sandbox")
	}
	cmd := exec.CommandContext(ctx, browser, append(args, fileURL(abs))...)
	cmd.WaitDelay = 5 * time.Second
	msg, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("print PDF with %s: %w: %s", filepath.Base(browser), err, tail(string(msg), 300))
	}
	if fi, err := os.Stat(out); err != nil || fi.Size() == 0 {
		return fmt.Errorf("print PDF with %s: no file written: %s", filepath.Base(browser), tail(string(msg), 300))
	}
	return nil
}

func fileURL(abs string) string {
	p := filepath.ToSlash(abs)
	if !strings.HasPrefix(p, "/") {
		p = "/" + p // C:/x -> /C:/x
	}
	return "file://" + strings.ReplaceAll(p, " ", "%20")
}

func tail(s string, n int) string {
	s = strings.TrimSpace(s)
	if r := []rune(s); len(r) > n {
		return "..." + string(r[len(r)-n:])
	}
	return s
}
