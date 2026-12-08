package apply

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/go-rod/rod"
)

// ErrClosed is returned (wrapped) when the form did not render because the
// posting is gone: the board's public API no longer has it, or the page
// says so. The job is not worth another try.
var ErrClosed = errors.New("closed posting")

var (
	closedClient  = &http.Client{Timeout: 20 * time.Second}
	greenhouseAPI = "https://boards-api.greenhouse.io"
	ashbyAPI      = "https://api.ashbyhq.com"
)

// formMissing explains a form that did not render: ErrClosed when the board
// API or the page text shows the posting is gone, else the old error.
func formMissing(ctx context.Context, page *rod.Page, target string, closedText *regexp.Regexp, err error) error {
	urls := []string{target}
	if info, e := page.Info(); e == nil && info.URL != target {
		urls = append(urls, info.URL)
	}
	for _, u := range urls {
		if closed, known := postingClosed(ctx, u); known {
			if closed {
				return fmt.Errorf("%w: the board's public API no longer lists %s", ErrClosed, u)
			}
			// Still open: the form failed for another reason.
			return fmt.Errorf("form did not render on %s (the posting is still open): %w", target, err)
		}
	}
	if closedText != nil {
		if m := closedText.FindString(pageText(page)); m != "" {
			return fmt.Errorf("%w: the page says %q", ErrClosed, m)
		}
	}
	return fmt.Errorf("form did not render on %s (closed posting?): %w", target, err)
}

// PostingClosed asks the board's public API, before any browser, whether
// a Greenhouse or Ashby posting is gone. known is false for other URLs or
// when the API did not answer.
func PostingClosed(ctx context.Context, rawURL string) (closed, known bool) {
	return postingClosed(ctx, rawURL)
}

// postingClosed asks the public job board API whether the posting behind a
// Greenhouse or Ashby URL is gone. known is false when the URL is of
// neither or the API did not answer.
func postingClosed(ctx context.Context, rawURL string) (closed, known bool) {
	if board, id, ok := greenhouseJob(rawURL); ok {
		code, _, err := getAPI(ctx, greenhouseAPI+"/v1/boards/"+url.PathEscape(board)+"/jobs/"+id)
		switch {
		case err != nil:
			return false, false
		case code == http.StatusOK:
			return false, true
		case code == http.StatusNotFound:
			return true, true
		}
		return false, false
	}
	if org, id, ok := ashbyJob(rawURL); ok {
		code, body, err := getAPI(ctx, ashbyAPI+"/posting-api/job-board/"+url.PathEscape(org))
		switch {
		case err != nil:
			return false, false
		case code == http.StatusNotFound:
			return true, true // no such board
		case code != http.StatusOK:
			return false, false
		}
		var b struct {
			Jobs []struct {
				ID string `json:"id"`
			} `json:"jobs"`
		}
		if json.Unmarshal(body, &b) != nil {
			return false, false
		}
		for _, j := range b.Jobs {
			if strings.EqualFold(j.ID, id) {
				return false, true
			}
		}
		return true, true
	}
	return false, false
}

func getAPI(ctx context.Context, u string) (int, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := closedClient.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	return resp.StatusCode, body, err
}

var ghJobPath = regexp.MustCompile(`^/([A-Za-z0-9_-]{2,60})/jobs/([0-9]{4,15})(?:/|$)`)

// greenhouseJob reads the board and job id of a Greenhouse posting or form
// URL: /<board>/jobs/<id> or /embed/job_app?for=<board>&token=<id>.
func greenhouseJob(rawURL string) (board, id string, ok bool) {
	u, err := url.Parse(rawURL)
	if err != nil || !strings.HasSuffix(u.Hostname(), "greenhouse.io") {
		return "", "", false
	}
	if m := ghJobPath.FindStringSubmatch(u.Path); m != nil && m[1] != "embed" {
		return m[1], m[2], true
	}
	q := u.Query()
	board, id = q.Get("for"), q.Get("token")
	if ghBoard.MatchString(board) && ghJID.MatchString(id) {
		return board, id, true
	}
	return "", "", false
}

// ashbyJob reads the board and posting id of jobs.ashbyhq.com/<org>/<id>.
func ashbyJob(rawURL string) (org, id string, ok bool) {
	u, err := url.Parse(rawURL)
	if err != nil || u.Hostname() != "jobs.ashbyhq.com" {
		return "", "", false
	}
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	if len(parts) < 2 || parts[0] == "" || !ashbyJID.MatchString(parts[1]) {
		return "", "", false
	}
	return parts[0], parts[1], true
}
