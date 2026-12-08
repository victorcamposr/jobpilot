package store

import (
	"context"
	"encoding/json"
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
	filled := json.RawMessage(`{"filled":[{"label":"Email","value":"x","source":"profile"}]}`)
	runs := []ApplyRun{
		{Live: true, Status: "submitted", At: day.Add(-time.Hour)},                                       // yesterday
		{Live: false, Status: "dry_run_ok", Detail: filled, At: day.Add(time.Hour)},                      // dry run
		{Live: true, Status: "failed", Detail: json.RawMessage(`{"filled":[]}`), At: day.Add(time.Hour)}, // form did not render
		{Live: true, Status: "failed", At: day.Add(time.Hour)},                                           // no embedded form
		{Live: true, Status: "needs_input", Detail: filled, At: day.Add(time.Hour)},                      // filled, then stopped
		{Live: true, Status: "submitted", At: day.Add(2 * time.Hour)},                                    // sent
		{Live: true, Status: "needs_owner", At: day.Add(2 * time.Hour)},                                  // sent, code pending
		{Live: true, Status: "failed", Detail: filled, At: day.Add(2 * time.Hour)},                       // filled, no confirmation
	}
	for _, r := range runs {
		r.JobID, r.Platform = id, "greenhouse"
		if _, err := s.RecordApplyRun(ctx, r); err != nil {
			t.Fatal(err)
		}
	}
	n, err := s.CappedRunsSince(ctx, "greenhouse", day)
	if err != nil || n != 4 {
		t.Fatalf("capped runs since midnight = %d, %v; want 4", n, err)
	}
	if n, _ := s.CappedRunsSince(ctx, "lever", day); n != 0 {
		t.Fatalf("lever runs = %d", n)
	}
	last, err := s.LastApplyRun(ctx)
	if err != nil || !last.At.Equal(day.Add(2*time.Hour)) || last.Platform != "greenhouse" || last.Company != "Acme" {
		t.Fatalf("last = %+v, %v", last, err)
	}
}
