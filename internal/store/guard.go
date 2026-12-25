package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"regexp"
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

// CappedRunsSince counts the attempts on a platform since a time that count
// toward its daily cap: live runs that got to work on the platform's form,
// that is a submission (or a submission an owner step holds) or any run that
// filled at least one field. A dry run, a page that never rendered the form
// and a posting with no form do not count: they never typed into the site.
func (s *Store) CappedRunsSince(ctx context.Context, platform string, since time.Time) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM apply_runs WHERE platform = ? AND at >= ? AND live = 1
		AND (status IN ('submitted', 'needs_owner') OR coalesce(json_array_length(detail, '$.filled'), 0) > 0)`,
		platform, ts(since)).Scan(&n)
	return n, err
}

// LastApply is the latest attempt on any platform.
type LastApply struct {
	At       time.Time // zero when there was none
	Platform string
	Company  string // company of the job
}

// LastApplyRun returns the latest attempt on any platform.
func (s *Store) LastApplyRun(ctx context.Context) (LastApply, error) {
	var last LastApply
	var at sql.NullString
	err := s.db.QueryRowContext(ctx, `SELECT r.at, r.platform, coalesce(j.company, '') FROM apply_runs r
		LEFT JOIN jobs j ON j.id = r.job_id ORDER BY r.at DESC, r.id DESC LIMIT 1`).Scan(&at, &last.Platform, &last.Company)
	if errors.Is(err, sql.ErrNoRows) {
		return last, nil
	}
	last.At = parseTS(at)
	return last, err
}

// FailureStreak is how many live attempts in a row, up to the latest one,
// failed with the same note.
type FailureStreak struct {
	Count int
	Note  string // of the latest attempt
}

// FailureStreaks returns the streak of every job whose latest live attempt
// failed. Dry runs neither count nor break a streak; numbers in a note
// (seconds, step ids) do not make it another failure.
func (s *Store) FailureStreaks(ctx context.Context) (map[int64]FailureStreak, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT job_id, status, coalesce(json_extract(detail, '$.note'), '')
		FROM apply_runs WHERE live = 1 AND job_id IS NOT NULL ORDER BY id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]FailureStreak{}
	over := map[int64]bool{} // jobs whose streak ended
	for rows.Next() {
		var id int64
		var status, note string
		if err := rows.Scan(&id, &status, &note); err != nil {
			return nil, err
		}
		if over[id] {
			continue
		}
		st, seen := out[id]
		if status != "failed" || (seen && !sameFailure(st.Note, note)) {
			over[id] = true
			continue
		}
		if !seen {
			st.Note = note
		}
		st.Count++
		out[id] = st
	}
	return out, rows.Err()
}

var digits = regexp.MustCompile(`\d+`)

func sameFailure(a, b string) bool {
	return digits.ReplaceAllString(a, "0") == digits.ReplaceAllString(b, "0")
}
