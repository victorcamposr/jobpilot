package redirect

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync/atomic"
	"testing"
)

func TestIsShort(t *testing.T) {
	r := New("test")
	for raw, want := range map[string]bool{
		"https://grnh.se/abc123":                   true,
		"https://lnkd.in/dXyZ":                     true,
		"http://www.bit.ly/x":                      true,
		"https://boards.greenhouse.io/acme/jobs/1": false,
		"https://jobs.lever.co/acme/1":             false,
		"not a url":                                false,
	} {
		if got := r.IsShort(raw); got != want {
			t.Errorf("IsShort(%q) = %v, want %v", raw, got, want)
		}
	}
}

// shortener serves /g (302 to a Greenhouse posting), /chain (302 to /g),
// /page (lnkd.in-style interstitial) and /none (200 without a target).
func shortener(t *testing.T, targetHits *int32) (*Resolver, string) {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/g", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://boards.greenhouse.io/acme/jobs/4242?gh_src=x", http.StatusFound)
	})
	mux.HandleFunc("/chain", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/g", http.StatusMovedPermanently)
	})
	mux.HandleFunc("/page", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodHead {
			w.WriteHeader(http.StatusOK)
			return
		}
		_, _ = w.Write([]byte(`<html><body><p>This link will take you to a page that's not on LinkedIn</p>
<a class="artdeco-button" data-tracking-control-name="external_url_click" data-tracking-will-navigate href="https://jobs.lever.co/acme/abc-123?a=1&amp;b=2">https://jobs.lever.co/acme/abc-123</a></body></html>`))
	})
	mux.HandleFunc("/none", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`<html><body>nothing here</body></html>`))
	})
	mux.HandleFunc("/target", func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(targetHits, 1)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	u, _ := url.Parse(srv.URL)
	return &Resolver{Client: srv.Client(), Hosts: []string{u.Host}}, srv.URL
}

func TestResolve(t *testing.T) {
	var hits int32
	r, base := shortener(t, &hits)
	ctx := context.Background()
	cases := map[string]string{
		base + "/g":                       "https://boards.greenhouse.io/acme/jobs/4242?gh_src=x",
		base + "/chain":                   "https://boards.greenhouse.io/acme/jobs/4242?gh_src=x",
		base + "/page":                    "https://jobs.lever.co/acme/abc-123?a=1&b=2",
		"https://jobs.ashbyhq.com/acme/1": "https://jobs.ashbyhq.com/acme/1",
	}
	for in, want := range cases {
		got, err := r.Resolve(ctx, in)
		if err != nil || got != want {
			t.Errorf("Resolve(%s) = %q, %v; want %q", in, got, err, want)
		}
	}
	if _, err := r.Resolve(ctx, base+"/none"); err == nil {
		t.Error("a short link without a target resolved")
	}
	if hits != 0 {
		t.Errorf("the target was requested %d times", hits)
	}
}

func TestInterstitialMetaRefresh(t *testing.T) {
	got := interstitialTarget(`<meta http-equiv="refresh" content="0;URL='https://job-boards.greenhouse.io/acme/jobs/9'">`)
	if got != "https://job-boards.greenhouse.io/acme/jobs/9" {
		t.Errorf("meta refresh target = %q", got)
	}
	if got := interstitialTarget(`<meta http-equiv="refresh" content="0;url=javascript:alert(1)">`); got != "" {
		t.Errorf("javascript target accepted: %q", got)
	}
}
