package guard

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/victorcamposr/jobpilot/internal/store"
)

func TestLoadSettings(t *testing.T) {
	dir := t.TempDir()
	s, err := LoadSettings(filepath.Join(dir, "missing.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if s.Cap("linkedin") != 12 || s.Cap("gupy") != 15 || s.Cap("lever") != 20 || s.IsLive("greenhouse") {
		t.Fatalf("defaults wrong: %+v", s)
	}

	example, err := LoadSettings(filepath.Join("..", "..", "examples", "settings.yaml"))
	if err != nil {
		t.Fatalf("examples/settings.yaml: %v", err)
	}
	if example.Cap("linkedin") != 12 || example.Pacing.KeystrokeMS != (Range{40, 140}) || example.PauseHours != 72 {
		t.Fatalf("example settings: %+v", example)
	}
	if !filepath.IsAbs(example.ResumeDefaultPDF) {
		t.Fatalf("resume path not resolved: %q", example.ResumeDefaultPDF)
	}

	p := filepath.Join(dir, "settings.yaml")
	os.WriteFile(p, []byte("daily_caps: {lever: 3}\nlive: {lever: true}\n"), 0o600)
	s, err = LoadSettings(p)
	if err != nil {
		t.Fatal(err)
	}
	if s.Cap("lever") != 3 || s.Cap("linkedin") != 12 || !s.IsLive("lever") || s.IsLive("ashby") {
		t.Fatalf("merged settings wrong: caps %v live %v", s.DailyCaps, s.Live)
	}
	if s.Pacing.BetweenApplicationsS != (Range{45, 120}) {
		t.Fatalf("pacing default lost: %+v", s.Pacing)
	}

	os.WriteFile(p, []byte("live: {lever: yes}\npacing: {bogus_ms: {min: 1, max: 2}}\n"), 0o600)
	if _, err := LoadSettings(p); err == nil {
		t.Fatal("unknown pacing key accepted")
	}
	// Keys of other packages share the file.
	os.WriteFile(p, []byte("llm:\n  command: claude\n  model: sonnet\nlevels: [mid, unspecified]\nlive: {lever: yes}\n"), 0o600)
	if s, err := LoadSettings(p); err != nil || !s.IsLive("lever") {
		t.Fatalf("shared file: %v, live %v", err, s.Live)
	}
	os.WriteFile(p, []byte("pacing: {keystroke_ms: {min: 200, max: 100}}\n"), 0o600)
	if _, err := LoadSettings(p); err == nil {
		t.Fatal("min > max accepted")
	}
	os.WriteFile(p, []byte(""), 0o600)
	if s, err := LoadSettings(p); err != nil || s.RenderTimeout() != 15*time.Second {
		t.Fatalf("empty file: %v, render timeout %s", err, s.RenderTimeout())
	}
	os.WriteFile(p, []byte("render_timeout_s: 8\n"), 0o600)
	if s, err := LoadSettings(p); err != nil || s.RenderTimeout() != 8*time.Second {
		t.Fatalf("render_timeout_s: %v, %s", err, s.RenderTimeout())
	}
	os.WriteFile(p, []byte("render_timeout_s: 0\n"), 0o600)
	if _, err := LoadSettings(p); err == nil {
		t.Fatal("render_timeout_s 0 accepted")
	}
}

func TestPacerStaysInRange(t *testing.T) {
	p := NewPacer(Defaults().Pacing)
	for range 500 {
		if d := p.KeystrokeDelay(); d < 40*time.Millisecond || d > 140*time.Millisecond {
			t.Fatalf("keystroke %v out of range", d)
		}
		if d := p.ApplicationDelay(); d < 45*time.Second || d > 120*time.Second {
			t.Fatalf("application gap %v out of range", d)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := Sleep(ctx, time.Hour); err == nil {
		t.Fatal("sleep ignored a cancelled context")
	}
}

func TestDetectChallenge(t *testing.T) {
	cases := []struct {
		name string
		s    Snapshot
		kind string
	}{
		{"plain form", Snapshot{URL: "https://job-boards.greenhouse.io/acme/jobs/1", Title: "Job Application for Go Engineer", Text: "Apply for this job First Name"}, ""},
		{"invisible recaptcha badge", Snapshot{URL: "https://jobs.ashbyhq.com/acme/1/application", Frames: []Frame{
			{Src: "https://www.google.com/recaptcha/api2/anchor?ar=1&k=x&size=invisible", Visible: true, Width: 256, Height: 60}}}, ""},
		{"hidden challenge frame", Snapshot{URL: "https://x.test/", Frames: []Frame{
			{Src: "https://www.google.com/recaptcha/api2/bframe?k=x", Visible: false, Width: 400, Height: 580}}}, ""},
		{"recaptcha puzzle", Snapshot{URL: "https://x.test/", Frames: []Frame{
			{Src: "https://www.google.com/recaptcha/api2/bframe?k=x", Visible: true, Width: 400, Height: 580}}}, KindCaptcha},
		{"recaptcha checkbox", Snapshot{URL: "https://x.test/", Frames: []Frame{
			{Src: "https://www.google.com/recaptcha/api2/anchor?k=x&size=normal", Visible: true, Width: 304, Height: 78}}}, KindCaptcha},
		{"hcaptcha", Snapshot{URL: "https://x.test/", Frames: []Frame{
			{Src: "https://newassets.hcaptcha.com/captcha/v1/abc/static/hcaptcha.html#frame=checkbox", Visible: true, Width: 300, Height: 75}}}, KindCaptcha},
		{"arkose", Snapshot{URL: "https://www.linkedin.com/x", Frames: []Frame{
			{Src: "https://client-api.arkoselabs.com/fc/gc/?token=1", Visible: true, Width: 400, Height: 400}}}, KindCaptcha},
		{"linkedin checkpoint", Snapshot{URL: "https://www.linkedin.com/checkpoint/challenge/AgF?x=1"}, KindCheckpoint},
		{"unusual activity", Snapshot{URL: "https://www.linkedin.com/feed/", Text: "We've detected unusual activity from your account"}, KindUnusual},
		{"atividade incomum", Snapshot{URL: "https://www.linkedin.com/feed/", Text: "Detectamos atividade incomum na sua conta"}, KindUnusual},
		{"cloudflare", Snapshot{URL: "https://www.glassdoor.com.br/", Title: "Just a moment..."}, KindCaptcha},
		{"cloudflare block", Snapshot{URL: "https://secure.indeed.com/settings/account", Title: "Blocked - Indeed.com",
			Text: "Solicitação bloqueada O sistema bloqueou você."}, KindBlocked},
		{"403", Snapshot{URL: "https://www.catho.com.br/area-candidato/", Title: "403 Forbidden", Text: "403 Forbidden"}, KindBlocked},
		{"blocked in text", Snapshot{URL: "https://x.test/", Title: "x.test", Text: "Sorry, you have been blocked"}, KindBlocked},
		{"job about blocking", Snapshot{URL: "https://x.test/", Title: "Blockchain Engineer", Text: "Work on blocked transactions"}, ""},
	}
	for _, c := range cases {
		got, ok := DetectChallenge(c.s)
		if c.kind == "" && ok {
			t.Errorf("%s: false challenge %+v", c.name, got)
		}
		if c.kind != "" && (!ok || got.Kind != c.kind) {
			t.Errorf("%s: got %+v (%v), want %s", c.name, got, ok, c.kind)
		}
	}
}

func TestLoginWall(t *testing.T) {
	walls := []Snapshot{
		{URL: "https://www.linkedin.com/login?session_redirect=x"},
		{URL: "https://www.linkedin.com/authwall?trk=x"},
		{URL: "https://login.live.com/oauth20_authorize.srf?client_id=x"},
		{URL: "https://secure.indeed.com/auth?continue=x"},
		{URL: "https://programathor.com.br/users/sign_in"},
		{URL: "https://www.catho.com.br/", PasswordField: true, Text: "Faça login para continuar"},
	}
	for _, s := range walls {
		if _, ok := LoginWall(s); !ok {
			t.Errorf("not a wall: %s", s.URL)
		}
	}
	open := []Snapshot{
		{URL: "https://www.linkedin.com/feed/", Text: "Start a post"},
		{URL: "https://outlook.live.com/mail/0/", Text: "Inbox"},
		{URL: "https://www.authority.example/jobs"},
	}
	for _, s := range open {
		if c, ok := LoginWall(s); ok {
			t.Errorf("false wall on %s: %+v", s.URL, c)
		}
	}
}

type fakeStore struct {
	pause store.Pause
	on    bool
	runs  int
	since time.Time
}

func (f *fakeStore) ActivePause(context.Context, string) (store.Pause, bool, error) {
	return f.pause, f.on, nil
}
func (f *fakeStore) PausePlatform(_ context.Context, p string, until time.Time, reason string) error {
	f.pause, f.on = store.Pause{Platform: p, Until: until, Reason: reason}, true
	return nil
}
func (f *fakeStore) CappedRunsSince(_ context.Context, _ string, since time.Time) (int, error) {
	f.since = since
	return f.runs, nil
}

func TestGuard(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 6, 15, 30, 0, 0, time.Local)
	fs := &fakeStore{runs: 11}
	g := &Guard{Settings: Defaults(), Store: fs, Now: func() time.Time { return now }}
	if err := g.Allow(ctx, "linkedin"); err != nil {
		t.Fatalf("11 of 12: %v", err)
	}
	if !fs.since.Equal(time.Date(2026, 12, 6, 0, 0, 0, 0, time.Local)) {
		t.Fatalf("day starts at %v", fs.since)
	}
	fs.runs = 12
	if err := g.Allow(ctx, "linkedin"); !errors.Is(err, ErrCapReached) {
		t.Fatalf("12 of 12: %v", err)
	}
	if err := g.Allow(ctx, "lever"); err != nil {
		t.Fatalf("lever 12 of 20: %v", err)
	}
	until, err := g.Trip(ctx, "lever", Challenge{KindCaptcha, "captcha frame x"})
	if err != nil || !until.Equal(now.Add(72*time.Hour)) {
		t.Fatalf("trip: %v %v", until, err)
	}
	if err := g.Allow(ctx, "lever"); !errors.Is(err, ErrPaused) {
		t.Fatalf("after trip: %v", err)
	}
}
