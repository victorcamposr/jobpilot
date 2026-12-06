package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"
)

// Pause is a platform the apply engine must leave alone until Until.
type Pause struct {
	Platform string
	Until    time.Time
	Reason   string
	At       time.Time
}

// PausePlatform pauses a platform until the given time, replacing an earlier
// pause, and logs an event.
func (s *Store) PausePlatform(ctx context.Context, platform string, until time.Time, reason string) error {
	now := ts(s.now())
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `INSERT INTO platform_pauses (platform, until, reason, at) VALUES (?, ?, ?, ?)
		ON CONFLICT(platform) DO UPDATE SET until = excluded.until, reason = excluded.reason, at = excluded.at`,
		platform, ts(until), reason, now); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO events (job_id, kind, message, at) VALUES (NULL, 'platform_paused', ?, ?)`,
		platform+" until "+ts(until)+": "+reason, now); err != nil {
		return err
	}
	return tx.Commit()
}

// ActivePause returns the pause of a platform if it has not expired yet.
func (s *Store) ActivePause(ctx context.Context, platform string) (Pause, bool, error) {
	var p Pause
	var until, at sql.NullString
	err := s.db.QueryRowContext(ctx, `SELECT platform, until, reason, at FROM platform_pauses WHERE platform = ?`, platform).
		Scan(&p.Platform, &until, &p.Reason, &at)
	if errors.Is(err, sql.ErrNoRows) {
		return p, false, nil
	}
	if err != nil {
		return p, false, err
	}
	p.Until, p.At = parseTS(until), parseTS(at)
	return p, s.now().Before(p.Until), nil
}

// ClearPause lifts the pause of a platform.
func (s *Store) ClearPause(ctx context.Context, platform string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM platform_pauses WHERE platform = ?`, platform)
	return err
}

// ApplyRun is one attempt to fill (dry run) or submit (live) an application.
type ApplyRun struct {
	ID         int64
	JobID      int64
	Platform   string
	Live       bool
	Status     string
	Detail     json.RawMessage
	Screenshot string
	At         time.Time
}

// RecordApplyRun stores an apply attempt and logs an event for the job.
func (s *Store) RecordApplyRun(ctx context.Context, r ApplyRun) (int64, error) {
	at := r.At
	if at.IsZero() {
		at = s.now()
	}
	detail := r.Detail
	if len(detail) == 0 {
		detail = json.RawMessage("{}")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `INSERT INTO apply_runs (job_id, platform, live, status, detail, screenshot, at)
		VALUES (?, ?, ?, ?, ?, ?, ?)`, r.JobID, r.Platform, r.Live, r.Status, string(detail), r.Screenshot, ts(at))
	if err != nil {
		return 0, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}
	mode := "dry run"
	if r.Live {
		mode = "live"
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO events (job_id, kind, message, at) VALUES (?, 'apply', ?, ?)`,
		r.JobID, r.Platform+" "+mode+": "+r.Status, ts(at)); err != nil {
		return 0, err
	}
	return id, tx.Commit()
}

// ApplyRunsSince counts the attempts on a platform since a time. Every
// attempt counts against the daily cap, dry runs included: each one loads the
// platform's pages.
func (s *Store) ApplyRunsSince(ctx context.Context, platform string, since time.Time) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM apply_runs WHERE platform = ? AND at >= ?`,
		platform, ts(since)).Scan(&n)
	return n, err
}

// LastApplyRun returns the time of the latest attempt on any platform.
func (s *Store) LastApplyRun(ctx context.Context) (time.Time, error) {
	var at sql.NullString
	if err := s.db.QueryRowContext(ctx, `SELECT max(at) FROM apply_runs`).Scan(&at); err != nil {
		return time.Time{}, err
	}
	return parseTS(at), nil
}
