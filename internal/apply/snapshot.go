package apply

import (
	"github.com/go-rod/rod"

	"github.com/victorcamposr/jobpilot/internal/browser"
	"github.com/victorcamposr/jobpilot/internal/guard"
)

// Snapshot reads what challenge detection needs from the page.
func Snapshot(page *rod.Page) (guard.Snapshot, error) { return browser.Snapshot(page) }

// checkChallenge returns the challenge the page shows, if any. loginWall
// also counts a sign-in page (an ATS form never needs one).
func checkChallenge(page *rod.Page, loginWall bool) (*guard.Challenge, error) {
	return browser.Challenge(page, loginWall)
}
