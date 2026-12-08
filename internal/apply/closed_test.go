package apply

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestPostingClosed(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/boards/acme/jobs/1111":
			w.Write([]byte(`{"id":1111}`))
		case "/v1/boards/acme/jobs/2222", "/posting-api/job-board/gone":
			http.NotFound(w, r)
		case "/posting-api/job-board/acme":
			w.Write([]byte(`{"jobs":[{"id":"11c70bea-e807-4f35-bde7-7422e639290b"}]}`))
		default:
			http.Error(w, "boom", http.StatusInternalServerError)
		}
	}))
	defer srv.Close()
	oldGH, oldAshby := greenhouseAPI, ashbyAPI
	greenhouseAPI, ashbyAPI = srv.URL, srv.URL
	defer func() { greenhouseAPI, ashbyAPI = oldGH, oldAshby }()

	ctx := context.Background()
	for _, c := range []struct {
		url           string
		closed, known bool
	}{
		{"https://job-boards.greenhouse.io/acme/jobs/1111", false, true},
		{"https://job-boards.greenhouse.io/acme/jobs/2222?gh_src=x", true, true},
		{"https://job-boards.greenhouse.io/embed/job_app?for=acme&token=2222", true, true},
		{"https://job-boards.greenhouse.io/other/jobs/3333", false, false}, // API error
		{"https://boards.greenhouse.io/embed/job_app?token=2222", false, false},
		{"https://jobs.ashbyhq.com/acme/11c70bea-e807-4f35-bde7-7422e639290b/application", false, true},
		{"https://jobs.ashbyhq.com/acme/30cc053e-33dc-4924-a870-2cf41c296b01", true, true},
		{"https://jobs.ashbyhq.com/gone/30cc053e-33dc-4924-a870-2cf41c296b01", true, true},
		{"https://jobs.ashbyhq.com/acme", false, false},
		{"https://jobs.lever.co/acme/1", false, false},
	} {
		closed, known := postingClosed(ctx, c.url)
		if closed != c.closed || known != c.known {
			t.Errorf("%s: closed=%v known=%v, want %v %v", c.url, closed, known, c.closed, c.known)
		}
	}
}
