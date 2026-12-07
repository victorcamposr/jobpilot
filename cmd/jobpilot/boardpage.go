package main

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/go-rod/rod"

	"github.com/victorcamposr/jobpilot/internal/browser"
	"github.com/victorcamposr/jobpilot/internal/guard"
	"github.com/victorcamposr/jobpilot/internal/source"
	"github.com/victorcamposr/jobpilot/internal/store"
)

// applyLinksJS lists the links of a job board page that look like its
// apply button: text first ("Apply", "Candidatar-se"), then any link to an
// applicant tracking system.
const applyLinksJS = `() => {
  const vis = (e) => { const r = e.getBoundingClientRect(); return r.width > 0 && r.height > 0; };
  const out = [];
  for (const a of document.querySelectorAll('a[href]')) {
    const t = (a.innerText || a.getAttribute('aria-label') || '').trim().replace(/\s+/g, ' ');
    if (/^(apply|apply now|apply for this (job|position|role)|apply on [^ ]+( website)?|candidatar(-se)?|candidate-se|aplicar|quero me candidatar)\b/i.test(t) && vis(a)) {
      out.push(a.href);
    }
  }
  return out;
}`

// errBoardChallenge is a board page behind a human check.
var errBoardChallenge = errors.New("board page challenge")

// employerInBrowser reads the employer's apply link from a job board page
// in the robot browser, for boards that refuse plain HTTP (Himalayas
// answers 403). A human check pauses the board: the owner opens it once
// with the browser visible.
func (ap *applier) employerInBrowser(ctx context.Context, job *store.JobRecord) (string, error) {
	board := boardName(job.ApplyURL)
	if err := ap.guard.Allow(ctx, board); err != nil {
		return "", err
	}
	page, done, err := ap.page(ctx)
	if err != nil {
		return "", err
	}
	defer done()
	snap, err := openBoard(page, job.ApplyURL)
	if err != nil {
		return "", err
	}
	if c, ok := guard.DetectChallenge(snap); ok {
		until, _ := ap.guard.Trip(ctx, board, c)
		return "", fmt.Errorf("%w: %s: %s (%s paused until %s)", errBoardChallenge, c.Kind, c.Reason, board, until.Local().Format("2006-01-02 15:04"))
	}
	if html, err := page.HTML(); err == nil {
		if u := source.UniqueATSLink(html); u != "" {
			return u, nil
		}
	}
	r, err := page.Timeout(10 * time.Second).Eval(applyLinksJS)
	if err != nil {
		return "", err
	}
	var links []string
	for _, v := range r.Value.Arr() {
		links = append(links, v.Str())
	}
	for _, l := range links {
		if !sameBoard(l, job.ApplyURL) {
			return l, nil
		}
	}
	// The apply button points back at the board (a tracking redirect):
	// follow it and keep where it lands when that is off the board.
	for _, l := range links {
		snap, err := openBoard(page, l)
		if err != nil {
			continue
		}
		if _, ok := guard.DetectChallenge(snap); ok {
			return "", fmt.Errorf("%w on %s", errBoardChallenge, l)
		}
		if !sameBoard(snap.URL, job.ApplyURL) {
			return snap.URL, nil
		}
	}
	return "", source.ErrNoEmployerLink
}

func openBoard(page *rod.Page, u string) (guard.Snapshot, error) {
	if err := page.Timeout(45 * time.Second).Navigate(u); err != nil {
		return guard.Snapshot{}, err
	}
	_ = page.Timeout(30 * time.Second).WaitLoad()
	_ = page.Timeout(10*time.Second).WaitDOMStable(time.Second, 0)
	return browser.Snapshot(page)
}

// boardName is the platform name of a job board URL (himalayas.app ->
// himalayas), used for its pause.
func boardName(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return "board"
	}
	h := strings.TrimPrefix(u.Hostname(), "www.")
	if i := strings.IndexByte(h, '.'); i > 0 {
		return h[:i]
	}
	return h
}

func sameBoard(a, b string) bool {
	ua, err1 := url.Parse(a)
	ub, err2 := url.Parse(b)
	if err1 != nil || err2 != nil {
		return true
	}
	return strings.TrimPrefix(ua.Hostname(), "www.") == strings.TrimPrefix(ub.Hostname(), "www.")
}
