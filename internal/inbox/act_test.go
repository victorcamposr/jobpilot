package inbox

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/victorcamposr/jobpilot/internal/browser"
	"github.com/victorcamposr/jobpilot/internal/store"
)

// TestProcessActions: the action is stored with the e-mail, and a link
// jobpilot confirms or a nudge it ignores leaves the application alone.
func TestProcessActions(t *testing.T) {
	ctx := context.Background()
	s := openStore(t)
	globex := addJob(t, s, "Globex", "Backend Engineer (Go)", "https://globex.gupy.io/jobs/1", "gupy", store.StatusApplied)
	hooli := addJob(t, s, "Hooli", "Platform Engineer", "https://jobs.ashbyhq.com/hooli/1", "ashby", store.StatusApplied)
	jobs, err := s.AppliedJobs(ctx)
	if err != nil {
		t.Fatal(err)
	}
	day := time.Date(2026, 12, 8, 9, 0, 0, 0, time.Local)
	msgs := []Message{
		{Folder: "inbox", Sender: "Globex", Address: "no-reply@gupy.io", At: day,
			Subject: "Confirme seu e-mail para continuar sua candidatura na Globex",
			Text:    "Para continuar sua candidatura para Backend Engineer (Go), confirme seu e-mail.",
			Links:   []Link{{Text: "Confirmar e-mail", URL: "https://login.gupy.io/confirm?t=1"}}},
		{Folder: "inbox", Sender: "Hooli", Address: "no-reply@ashbyhq.com", At: day.Add(time.Hour),
			Subject: "Hooli: schedule your interview", Text: "Next step: pick a time for your interview with the team.",
			Links: []Link{{Text: "Pick a time", URL: "https://calendly.com/hooli/30"}}},
	}
	p := &Processor{Store: s}
	sum, err := p.Process(ctx, &Linker{Jobs: jobs}, msgs)
	if err != nil {
		t.Fatal(err)
	}
	if sum.New != 2 || sum.ByAction[ActConfirm] != 1 || sum.ByAction[ActOwner] != 1 {
		t.Fatalf("summary %+v", sum)
	}
	if st, _, _ := s.Application(ctx, globex); st != store.StatusApplied {
		t.Fatalf("globex moved to %s", st)
	}
	if st, _, _ := s.Application(ctx, hooli); st != store.StatusNeedsOwner {
		t.Fatalf("hooli: %s", st)
	}
	todo, err := s.InboxToConfirm(ctx, day.Add(-time.Hour))
	if err != nil || len(todo) != 1 || todo[0].Link != "https://login.gupy.io/confirm?t=1" || todo[0].JobID != globex {
		t.Fatalf("to confirm %+v %v", todo, err)
	}
}

// confirmPages are the pages a confirmation link may land on.
var confirmPages = map[string]string{
	"/done":   `<p>Seu e-mail foi confirmado.</p>`,
	"/button": `<p>Quase lá.</p><button onclick="document.body.innerHTML='<p>E-mail verified</p>'">Confirmar e-mail</button>`,
	"/form": `<form><input name="phone"><button onclick="document.title='clicked'; return false">Confirm</button></form>
		<script>document.querySelector('button').addEventListener('click', () => fetch('/clicked'))</script>`,
	"/two": `<button onclick="fetch('/clicked')">Confirm</button><button onclick="fetch('/clicked')">Cancel</button>`,
}

func TestActorFixtures(t *testing.T) {
	if testing.Short() {
		t.Skip("short: no browser")
	}
	bin, err := browser.Find("")
	if err != nil {
		t.Skip("no browser:", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	b, err := browser.Launch(ctx, browser.Options{Bin: bin, ProfileDir: filepath.Join(t.TempDir(), "browser"), Mode: browser.Headless})
	if err != nil {
		t.Skip("browser did not start:", err)
	}
	defer b.Close()
	var clicked atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/clicked" {
			clicked.Add(1)
			return
		}
		body, ok := confirmPages[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprintf(w, "<!doctype html><html><body>%s</body></html>", body)
	}))
	defer srv.Close()

	s := openStore(t)
	job := addJob(t, s, "Globex", "Backend Engineer (Go)", "https://globex.gupy.io/jobs/1", "gupy", store.StatusApplied)
	at := time.Now().Add(-time.Hour)
	ids := map[string]int64{}
	for i, path := range []string{"/done", "/button", "/form", "/two", "/untrusted"} {
		id, _, err := s.SaveInboxMessage(ctx, store.InboxMessage{JobID: job, Address: "no-reply@gupy.io", Subject: "Confirme seu e-mail " + path,
			ReceivedAt: at.Add(time.Duration(i) * time.Minute), Kind: store.MailNextStep, Step: StepVerify, Link: srv.URL + path,
			Action: ActConfirm, ActionReason: ReasonConfirm})
		if err != nil {
			t.Fatal(err)
		}
		ids[path] = id
	}
	home := t.TempDir()
	a := &Actor{Browser: b, Store: s, Home: home, Settle: 300 * time.Millisecond,
		Trusted: func(link, _ string, _ bool) bool { return !strings.HasSuffix(link, "/untrusted") }}
	sum, err := a.Run(ctx, at.Add(-time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if sum.Done != 2 || sum.Owner != 3 || sum.Failed != 0 {
		t.Fatalf("summary %+v", sum)
	}
	if n := clicked.Load(); n != 0 {
		t.Fatalf("a button was clicked on a page with a field or two buttons (%d)", n)
	}
	acted, err := s.InboxActedBetween(ctx, time.Now().Add(-time.Hour), time.Now().Add(time.Hour))
	if err != nil || len(acted) != 5 {
		t.Fatalf("acted %d %v", len(acted), err)
	}
	by := map[int64]store.InboxMessage{}
	for _, m := range acted {
		by[m.ID] = m
	}
	want := map[string]struct {
		result, note string
		shot         bool
	}{
		"/done":      {store.ActResultDone, "confirmed", true},
		"/button":    {store.ActResultDone, `clicked "Confirmar e-mail"`, true},
		"/form":      {store.ActResultOwner, "asks for more", true},
		"/two":       {store.ActResultOwner, "waits for a click", true},
		"/untrusted": {store.ActResultOwner, "not opened", false},
	}
	for path, w := range want {
		m := by[ids[path]]
		if m.ActionResult != w.result || !strings.Contains(m.ActionNote, w.note) || (m.ActionShot != "") != w.shot {
			t.Errorf("%s: %s %q shot %q", path, m.ActionResult, m.ActionNote, m.ActionShot)
			continue
		}
		if w.shot {
			if _, err := os.Stat(filepath.Join(home, m.ActionShot)); err != nil {
				t.Errorf("%s: %v", path, err)
			}
		}
	}
	if !strings.HasSuffix(by[ids["/button"]].ActionShot, "-after.png") {
		t.Errorf("button: the screenshot after the click is %q", by[ids["/button"]].ActionShot)
	}
	// A second run opens nothing.
	if sum, err := a.Run(ctx, at.Add(-time.Hour)); err != nil || sum.Done+sum.Owner+sum.Failed != 0 {
		t.Fatalf("second run %+v %v", sum, err)
	}
}
