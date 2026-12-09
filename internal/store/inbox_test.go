package store

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"
)

func TestInboxMigrationFromV3(t *testing.T) {
	// A database left at version 3 (before the inbox) migrates in place.
	path := filepath.Join(t.TempDir(), "jobpilot.db")
	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	for i, m := range migrations[:3] {
		if _, err := db.Exec(m); err != nil {
			t.Fatalf("migration %d: %v", i+1, err)
		}
	}
	if _, err := db.Exec(`PRAGMA user_version = 3`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	s, err := Open(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var v int
	if err := s.db.QueryRow(`PRAGMA user_version`).Scan(&v); err != nil || v != len(migrations) {
		t.Fatalf("user_version %d (%v), want %d", v, err, len(migrations))
	}
	if n := count(t, s, "inbox_messages"); n != 0 {
		t.Fatalf("inbox_messages has %d rows", n)
	}
}

func TestInboxMessages(t *testing.T) {
	ctx := context.Background()
	s := open(t)
	id, _, err := s.UpsertJob(ctx, job("greenhouse", "1", "Globex", "Backend Engineer (Go)", "https://boards.greenhouse.io/globex/jobs/1"))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetStatus(ctx, id, StatusApplied, "greenhouse: submitted"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RecordApplyRun(ctx, ApplyRun{JobID: id, Platform: "greenhouse", Live: true, Status: "submitted", At: time.Now()}); err != nil {
		t.Fatal(err)
	}
	jobs, err := s.AppliedJobs(ctx)
	if err != nil || len(jobs) != 1 || jobs[0].Platform != "greenhouse" || jobs[0].Status != StatusApplied {
		t.Fatalf("AppliedJobs = %+v, %v", jobs, err)
	}

	at := time.Date(2026, 12, 8, 17, 27, 31, 0, time.UTC)
	m := InboxMessage{JobID: id, Address: "no-reply@us.greenhouse-mail.io", Subject: "Thank you for applying", ReceivedAt: at,
		Kind: MailConfirmation, Platform: "greenhouse", Company: "Globex", DecidedBy: "rule"}
	if _, created, err := s.SaveInboxMessage(ctx, m); err != nil || !created {
		t.Fatalf("first save: %v %v", created, err)
	}
	// The same e-mail read again (same minute) is not stored twice.
	m.ReceivedAt = at.Add(10 * time.Second)
	if _, created, err := s.SaveInboxMessage(ctx, m); err != nil || created {
		t.Fatalf("second save: %v %v", created, err)
	}
	if ok, _ := s.InboxKnown(ctx, MailKey(m.Address, " Thank  you for applying", at)); !ok {
		t.Fatal("InboxKnown: the key ignores spaces and seconds")
	}
	got, err := s.InboxReceivedSince(ctx, at.Add(-time.Hour))
	if err != nil || len(got) != 1 || got[0].Title != "Backend Engineer (Go)" || got[0].JobID != id {
		t.Fatalf("InboxReceivedSince = %+v, %v", got, err)
	}
	if got, _ := s.InboxReceivedSince(ctx, at.Add(time.Hour)); len(got) != 0 {
		t.Fatalf("future window has %d", len(got))
	}
	day, _ := s.InboxSeenBetween(ctx, time.Now().Add(-time.Hour), time.Now().Add(time.Hour))
	if len(day) != 1 {
		t.Fatalf("InboxSeenBetween = %d", len(day))
	}
	// Deleting the job keeps the e-mail, unlinked.
	if _, err := s.db.Exec(`DELETE FROM jobs WHERE id = ?`, id); err != nil {
		t.Fatal(err)
	}
	got, _ = s.InboxReceivedSince(ctx, at.Add(-time.Hour))
	if len(got) != 1 || got[0].JobID != 0 {
		t.Fatalf("after delete: %+v", got)
	}
}

func TestInboxActions(t *testing.T) {
	ctx := context.Background()
	s := open(t)
	id, _, err := s.UpsertJob(ctx, job("gupy", "7", "Globex", "Go Developer", "https://globex.gupy.io/jobs/7"))
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 12, 8, 9, 0, 0, 0, time.UTC)
	confirm := InboxMessage{JobID: id, Address: "no-reply@gupy.io", Subject: "Confirme seu e-mail", ReceivedAt: at,
		Kind: MailNextStep, Step: "verify", Link: "https://login.gupy.io/confirm?t=1", Action: ActionConfirm, ActionReason: "e-mail confirmation"}
	cid, _, err := s.SaveInboxMessage(ctx, confirm)
	if err != nil {
		t.Fatal(err)
	}
	owner := InboxMessage{Address: "talent@hooli.example", Subject: "Interview", ReceivedAt: at.Add(time.Minute),
		Kind: MailNextStep, Step: "schedule", Action: ActionOwner, ActionReason: "interview to schedule"}
	if _, _, err := s.SaveInboxMessage(ctx, owner); err != nil {
		t.Fatal(err)
	}
	todo, err := s.InboxToConfirm(ctx, at.Add(-time.Hour))
	if err != nil || len(todo) != 1 || todo[0].ID != cid || todo[0].Action != ActionConfirm || todo[0].ActionReason != "e-mail confirmation" {
		t.Fatalf("InboxToConfirm = %+v, %v", todo, err)
	}
	if err := s.SetInboxActed(ctx, cid, ActResultDone, "opened login.gupy.io", "out/inbox-actions/a.png"); err != nil {
		t.Fatal(err)
	}
	if todo, _ := s.InboxToConfirm(ctx, at.Add(-time.Hour)); len(todo) != 0 {
		t.Fatalf("acted on twice: %+v", todo)
	}
	acted, err := s.InboxActedBetween(ctx, time.Now().Add(-time.Hour), time.Now().Add(time.Hour))
	if err != nil || len(acted) != 1 || acted[0].ActionResult != ActResultDone || acted[0].ActionShot != "out/inbox-actions/a.png" || acted[0].ActedAt.IsZero() {
		t.Fatalf("InboxActedBetween = %+v, %v", acted, err)
	}
	var n int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM events WHERE job_id = ? AND kind = 'inbox_action' AND message LIKE 'done: opened%'`, id).Scan(&n); err != nil || n != 1 {
		t.Fatalf("events %d %v", n, err)
	}
	if err := s.SetInboxActed(ctx, 9999, ActResultDone, "", ""); err != ErrNotFound {
		t.Fatalf("unknown id: %v", err)
	}
}
