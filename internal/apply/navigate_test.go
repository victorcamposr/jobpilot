package apply

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// A page that redirects by script while it is still loading.
func TestNavigateFollowsARedirectDuringTheLoad(t *testing.T) {
	b, _ := startBrowser(t)
	mux := http.NewServeMux()
	hop := func(from, to string) {
		mux.HandleFunc(from, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprintf(w, `<script>setTimeout(() => location.href = %q, 400)</script><img src="/slow.png">`, to)
		})
	}
	hop("/apply", "/signin")
	hop("/signin", "/form")
	mux.HandleFunc("/form", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, `<form><input name="email"></form>`)
	})
	mux.HandleFunc("/slow.png", func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(5 * time.Second):
		}
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	page, err := b.NewPage()
	if err != nil {
		t.Fatal(err)
	}
	defer page.Close()
	if err := navigate(context.Background(), page, srv.URL+"/apply"); err != nil {
		t.Fatal(err)
	}
	if ok, _, err := page.Has("form input"); err != nil || !ok {
		t.Fatalf("the wait ended before the form: has=%v err=%v", ok, err)
	}
}
