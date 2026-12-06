package store

import (
	"context"
	"testing"
	"time"
)

func TestPlatformPause(t *testing.T) {
	ctx := context.Background()
	s := open(t)
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return now }

	if _, on, err := s.ActivePause(ctx, "linkedin"); err != nil || on {
		t.Fatalf("fresh store: pause %v, err %v", on, err)
	}
	if err := s.PausePlatform(ctx, "linkedin", now.Add(72*time.Hour), "checkpoint"); err != nil {
		t.Fatal(err)
	}
	p, on, err := s.ActivePause(ctx, "linkedin")
	if err != nil || !on || p.Reason != "checkpoint" || !p.Until.Equal(now.Add(72*time.Hour)) {
		t.Fatalf("pause = %+v on=%v err=%v", p, on, err)
	}
	now = now.Add(73 * time.Hour)
	if _, on, _ := s.ActivePause(ctx, "linkedin"); on {
		t.Fatal("pause still active after it expired")
	}
	if err := s.ClearPause(ctx, "linkedin"); err != nil {
		t.Fatal(err)
	}
	if n := count(t, s, "platform_pauses"); n != 0 {
		t.Fatalf("platform_pauses = %d after clear", n)
	}
}

func TestApplyRuns(t *testing.T) {
	ctx := context.Background()
	s := open(t)
	day := time.Date(2026, 12, 6, 0, 0, 0, 0, time.UTC)
	id, _, err := s.UpsertJob(ctx, job("greenhouse", "1", "Acme", "Go Engineer", "https://job-boards.greenhouse.io/acme/jobs/1"))
	if err != nil {
		t.Fatal(err)
	}
	for i, at := range []time.Time{day.Add(-time.Hour), day.Add(time.Hour), day.Add(2 * time.Hour)} {
		if _, err := s.RecordApplyRun(ctx, ApplyRun{JobID: id, Platform: "greenhouse", Live: i == 2, Status: "dry_run_ok", At: at}); err != nil {
			t.Fatal(err)
		}
	}
	n, err := s.ApplyRunsSince(ctx, "greenhouse", day)
	if err != nil || n != 2 {
		t.Fatalf("runs since midnight = %d, %v; want 2", n, err)
	}
	if n, _ := s.ApplyRunsSince(ctx, "lever", day); n != 0 {
		t.Fatalf("lever runs = %d", n)
	}
	last, err := s.LastApplyRun(ctx)
	if err != nil || !last.Equal(day.Add(2*time.Hour)) {
		t.Fatalf("last = %v, %v", last, err)
	}
}
