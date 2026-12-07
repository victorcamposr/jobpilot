// Package redirect resolves short links (grnh.se, lnkd.in, bit.ly) to the
// page they lead to, so the apply engine picks the adapter of the real
// applicant tracking system. It only reads redirects: it never opens the
// target page.
package redirect

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// ShortHosts are the link shorteners and redirectors resolved before an
// adapter is chosen.
var ShortHosts = []string{
	"grnh.se", "lnkd.in", "bit.ly", "t.co", "tinyurl.com", "ow.ly", "buff.ly", "rebrand.ly", "shorturl.at", "cutt.ly", "is.gd",
}

// maxHops bounds a chain of redirects.
const maxHops = 6

// Resolver follows the redirects of short links.
type Resolver struct {
	Client    *http.Client
	UserAgent string
	// Hosts overrides ShortHosts (tests).
	Hosts []string
}

// New returns a resolver with a short timeout.
func New(userAgent string) *Resolver {
	return &Resolver{Client: &http.Client{Timeout: 20 * time.Second}, UserAgent: userAgent}
}

func (r *Resolver) hosts() []string {
	if r.Hosts != nil {
		return r.Hosts
	}
	return ShortHosts
}

// IsShort reports whether raw is on a link shortener.
func (r *Resolver) IsShort(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return false
	}
	h := strings.TrimPrefix(strings.ToLower(u.Host), "www.")
	for _, s := range r.hosts() {
		if h == s || strings.HasSuffix(h, "."+s) {
			return true
		}
	}
	return false
}

// ErrNoTarget is returned when a short link does not lead anywhere.
var ErrNoTarget = errors.New("the short link did not redirect")

// Resolve returns the first URL off the shorteners that raw leads to. A
// URL that is not a short link comes back as is, without a request. Only
// the shortener's answers are read: the target itself is never requested.
func (r *Resolver) Resolve(ctx context.Context, raw string) (string, error) {
	cur := strings.TrimSpace(raw)
	for hop := 0; hop < maxHops; hop++ {
		if !r.IsShort(cur) {
			return cur, nil
		}
		next, err := r.step(ctx, cur)
		if err != nil {
			return "", fmt.Errorf("resolve %s: %w", cur, err)
		}
		cur = next
	}
	return "", fmt.Errorf("resolve %s: more than %d redirects", raw, maxHops)
}

// step asks the shortener once: HEAD first, GET when HEAD gives no
// Location (some refuse HEAD, lnkd.in may answer with an interstitial page).
func (r *Resolver) step(ctx context.Context, cur string) (string, error) {
	for _, method := range []string{http.MethodHead, http.MethodGet} {
		loc, body, err := r.ask(ctx, method, cur)
		if err != nil {
			return "", err
		}
		if loc != "" {
			return loc, nil
		}
		if t := interstitialTarget(body); t != "" {
			return t, nil
		}
	}
	return "", ErrNoTarget
}

func (r *Resolver) ask(ctx context.Context, method, cur string) (loc, body string, err error) {
	req, err := http.NewRequestWithContext(ctx, method, cur, nil)
	if err != nil {
		return "", "", err
	}
	if r.UserAgent != "" {
		req.Header.Set("User-Agent", r.UserAgent)
	}
	c := *r.Client
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := c.Do(req)
	if err != nil {
		return "", "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		l := resp.Header.Get("Location")
		if l == "" {
			return "", "", nil
		}
		ref, err := resp.Request.URL.Parse(l)
		if err != nil {
			return "", "", err
		}
		return ref.String(), "", nil
	}
	if method == http.MethodGet && resp.StatusCode == http.StatusOK {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 512<<10))
		return "", string(b), nil
	}
	return "", "", nil
}

var (
	metaRefresh = regexp.MustCompile(`(?i)<meta[^>]+http-equiv=["']?refresh["']?[^>]+content=["'][^"']*url='?([^"'>\s]+)`)
	// lnkd.in's "this link will take you to a page that's not on LinkedIn".
	externalLink  = regexp.MustCompile(`(?i)<a[^>]+data-tracking-control-name=["']external_url_click["'][^>]*href=["']([^"']+)["']`)
	externalLink2 = regexp.MustCompile(`(?i)<a[^>]+href=["']([^"']+)["'][^>]*data-tracking-control-name=["']external_url_click["']`)
)

// interstitialTarget finds the target of a page that leads on by a meta
// refresh or a "continue" link instead of a redirect.
func interstitialTarget(body string) string {
	for _, re := range []*regexp.Regexp{externalLink, externalLink2, metaRefresh} {
		if m := re.FindStringSubmatch(body); m != nil {
			t := strings.NewReplacer("&amp;", "&").Replace(m[1])
			if u, err := url.Parse(t); err == nil && (u.Scheme == "http" || u.Scheme == "https") {
				return t
			}
		}
	}
	return ""
}
