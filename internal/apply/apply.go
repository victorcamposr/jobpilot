// Package apply fills job application forms in a real browser. One Adapter
// per applicant tracking system knows how to reach the form and where its
// submit button is; the shared form engine discovers the questions, asks the
// answer package for each one and types the answers at a human pace.
//
// Dry run fills everything, takes a full-page screenshot and never clicks
// submit.
package apply

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/go-rod/rod"

	"github.com/victorcamposr/jobpilot/internal/apply/answer"
	"github.com/victorcamposr/jobpilot/internal/guard"
	"github.com/victorcamposr/jobpilot/internal/profile"
)

// Status of an apply attempt.
type Status string

const (
	StatusSubmitted  Status = "submitted"
	StatusDryRunOK   Status = "dry_run_ok"
	StatusNeedsInput Status = "needs_input"
	StatusFailed     Status = "failed"
	StatusChallenge  Status = "challenge"
	// StatusNeedsOwner: filled and submitted, but a step only the owner can
	// do holds it (an e-mail code the mailbox could not read).
	StatusNeedsOwner Status = "needs_owner"
)

// Job is the posting to apply to.
type Job struct {
	answer.Job
	ApplyURL string
}

// Input is everything an adapter needs.
type Input struct {
	Job        Job
	Profile    *profile.Profile
	Answers    *profile.Answers
	ResumePDF  string
	ResumeDOCX string
	// CoverLetter is a text file with a tailored cover letter (optional).
	CoverLetter string
	// ResumeDefault is the default resume (settings.yaml). A dry run on a
	// board that keeps uploaded resumes selects it or a tailored one
	// already there instead of uploading a new file.
	ResumeDefault string
	DryRun        bool
	// Screenshot is where the full-page screenshot goes.
	Screenshot string
	Pacer      *guard.Pacer
	// Fallback answers what the rules cannot (nil: answer.Unknown).
	Fallback answer.Answerer
	// Mail reads a code the site e-mails after submit (nil: none).
	Mail CodeReader
	// SignIn signs in to the site in this tab (Gupy, whose session ends
	// with the browser, and Sólides); nil: the adapter does not sign in.
	SignIn func(ctx context.Context, page *rod.Page) error
	Now    func() time.Time
	// RenderTimeout is how long the loaded page may take to show the form
	// (0: 15 seconds).
	RenderTimeout time.Duration
}

func (in Input) renderTimeout() time.Duration {
	if in.RenderTimeout > 0 {
		return in.RenderTimeout
	}
	return 15 * time.Second
}

// Filled is a field the engine answered.
type Filled struct {
	Label  string `json:"label"`
	Value  string `json:"value"`
	Source string `json:"source"`
}

// Question is a field left unanswered.
type Question struct {
	Label    string      `json:"label"`
	Kind     answer.Kind `json:"kind"`
	Required bool        `json:"required"`
	Options  []string    `json:"options,omitempty"`
	Note     string      `json:"note,omitempty"`
}

// Result of an apply attempt.
type Result struct {
	Status       Status               `json:"status"`
	Adapter      string               `json:"adapter"`
	URL          string               `json:"url"`
	Filled       []Filled             `json:"filled"`
	Skipped      []Filled             `json:"skipped,omitempty"` // optional fields left empty on purpose
	Unanswered   []Question           `json:"unanswered"`
	Instructions []answer.Instruction `json:"instructions,omitempty"`
	Screenshot   string               `json:"screenshot,omitempty"`
	Challenge    *guard.Challenge     `json:"challenge,omitempty"`
	Note         string               `json:"note,omitempty"`
	// RenderS is how many seconds the loaded page took to show the form.
	RenderS float64 `json:"render_s,omitempty"`
}

// FilledMap returns the filled fields as label -> value.
func (r Result) FilledMap() map[string]string {
	m := make(map[string]string, len(r.Filled))
	for _, f := range r.Filled {
		m[f.Label] = f.Value
	}
	return m
}

// Adapter applies on one applicant tracking system.
type Adapter interface {
	Name() string
	Match(rawURL string) bool
	Apply(ctx context.Context, page *rod.Page, in Input) (Result, error)
}

// Adapters returns every adapter, in matching order.
func Adapters() []Adapter {
	out := []Adapter{Greenhouse{}, Lever{}, Ashby{}, LinkedIn{}, Gupy{}, Solides{}}
	for _, s := range Sites {
		out = append(out, Generic{Site: s})
	}
	return out
}

// For returns the adapter that handles a URL.
func For(rawURL string) (Adapter, bool) {
	for _, a := range Adapters() {
		if a.Match(rawURL) {
			return a, true
		}
	}
	return nil, false
}

// ErrChallenge is returned (wrapped) when a page asks for a human.
var ErrChallenge = errors.New("challenge")

func host(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return ""
	}
	return u.Hostname()
}

// ScreenshotPath is out/<job-id>/apply-<adapter>.png in the data dir.
func ScreenshotPath(home string, jobID int64, adapter string) string {
	return filepath.Join(home, "out", strconv.FormatInt(jobID, 10), "apply-"+adapter+".png")
}

// saveScreenshot writes a full-page PNG.
func saveScreenshot(page *rod.Page, path string) error {
	if path == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	png, err := page.Screenshot(true, nil)
	if err != nil {
		return fmt.Errorf("screenshot: %w", err)
	}
	return os.WriteFile(path, png, 0o600)
}
