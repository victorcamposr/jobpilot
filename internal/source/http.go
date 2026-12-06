package source

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// UserAgent identifies jobpilot to every board it calls.
const UserAgent = "jobpilot/0.1 (+https://github.com/victorcamposr/jobpilot)"

const maxBody = 32 << 20

// ErrRateLimited means the board answered 429.
var ErrRateLimited = errors.New("rate limited")

// StatusError is a non-2xx answer.
type StatusError struct {
	URL    string
	Status int
	Body   string
}

func (e *StatusError) Error() string {
	return fmt.Sprintf("GET %s: HTTP %d: %s", e.URL, e.Status, e.Body)
}

func (e *StatusError) Unwrap() error {
	if e.Status == http.StatusTooManyRequests {
		return ErrRateLimited
	}
	return nil
}

// Client is an HTTP client that waits Delay between two requests to the same
// host, so a long company list does not hammer one board.
type Client struct {
	HTTP  *http.Client
	Delay time.Duration

	mu   sync.Mutex
	next map[string]time.Time
}

// NewClient returns a client with sane timeouts and a one second delay per
// host.
func NewClient() *Client {
	return &Client{
		HTTP:  &http.Client{Timeout: 45 * time.Second},
		Delay: time.Second,
	}
}

// wait blocks until the host may be called again and books the next slot.
func (c *Client) wait(ctx context.Context, host string) error {
	c.mu.Lock()
	if c.next == nil {
		c.next = map[string]time.Time{}
	}
	now := time.Now()
	at := c.next[host]
	if at.Before(now) {
		at = now
	}
	c.next[host] = at.Add(c.Delay)
	c.mu.Unlock()

	d := time.Until(at)
	if d <= 0 {
		return nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// Get fetches a URL and returns the body and the response headers.
func (c *Client) Get(ctx context.Context, rawURL string, header http.Header) ([]byte, http.Header, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, nil, err
	}
	if err := c.wait(ctx, u.Host); err != nil {
		return nil, nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, nil, err
	}
	req.Header.Set("User-Agent", UserAgent)
	req.Header.Set("Accept", "application/json, application/rss+xml, */*;q=0.5")
	for k, v := range header {
		req.Header[k] = v
	}
	hc := c.HTTP
	if hc == nil {
		hc = http.DefaultClient
	}
	resp, err := hc.Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	if err != nil {
		return nil, nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		snippet := strings.TrimSpace(string(body))
		if len(snippet) > 200 {
			snippet = snippet[:200]
		}
		return nil, resp.Header, &StatusError{URL: rawURL, Status: resp.StatusCode, Body: snippet}
	}
	return body, resp.Header, nil
}

// GetJSON fetches a URL and decodes the JSON body into v.
func (c *Client) GetJSON(ctx context.Context, rawURL string, header http.Header, v any) ([]byte, error) {
	body, _, err := c.Get(ctx, rawURL, header)
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(body, v); err != nil {
		return body, fmt.Errorf("GET %s: decode: %w", rawURL, err)
	}
	return body, nil
}
