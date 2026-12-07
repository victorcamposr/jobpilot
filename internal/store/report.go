package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"
)

// RunRow is an apply attempt with the job it was for.
type RunRow struct {
	ApplyRun
	Title    string
	Company  string
	ApplyURL string
	Score    int
}

// RunsBetween lists the apply attempts made in [from, to), oldest first.
func (s *Store) RunsBetween(ctx context.Context, from, to time.Time) ([]RunRow, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT r.id, r.job_id, r.platform, r.live, r.status, r.detail, r.screenshot, r.at,
		       j.title, j.company, j.apply_url, COALESCE(sc.score, 0)
		FROM apply_runs r
		JOIN jobs j ON j.id = r.job_id
		LEFT JOIN scores sc ON sc.job_id = r.job_id
		WHERE r.at >= ? AND r.at < ?
		ORDER BY r.at, r.id`, ts(from), ts(to))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []RunRow
	for rows.Next() {
		var r RunRow
		var detail string
		var at sql.NullString
		var live int
		if err := rows.Scan(&r.ID, &r.JobID, &r.Platform, &live, &r.Status, &detail, &r.Screenshot, &at,
			&r.Title, &r.Company, &r.ApplyURL, &r.Score); err != nil {
			return nil, err
		}
		r.Live, r.Detail, r.At = live == 1, json.RawMessage(detail), parseTS(at)
		out = append(out, r)
	}
	return out, rows.Err()
}

// PendingJob is a job waiting on its owner (needs_input or needs_owner),
// with the detail of its latest apply attempt.
type PendingJob struct {
	JobID     int64
	Title     string
	Company   string
	ApplyURL  string
	Score     int
	Status    Status
	Note      string
	UpdatedAt time.Time
	Platform  string          // of the latest attempt
	RunStatus string          // of the latest attempt
	Detail    json.RawMessage // of the latest attempt, "{}" without one
}

// Pending lists the jobs in the given statuses, best score first.
func (s *Store) Pending(ctx context.Context, statuses ...Status) ([]PendingJob, error) {
	var out []PendingJob
	for _, st := range statuses {
		rows, err := s.db.QueryContext(ctx, `
			SELECT a.job_id, j.title, j.company, j.apply_url, COALESCE(sc.score, 0), a.status, a.note, a.updated_at,
			       COALESCE(r.platform, ''), COALESCE(r.status, ''), COALESCE(r.detail, '{}')
			FROM applications a
			JOIN jobs j ON j.id = a.job_id
			LEFT JOIN scores sc ON sc.job_id = a.job_id
			LEFT JOIN apply_runs r ON r.id = (SELECT MAX(id) FROM apply_runs WHERE job_id = a.job_id)
			WHERE a.status = ?
			ORDER BY COALESCE(sc.score, 0) DESC, a.job_id`, st)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var p PendingJob
			var at sql.NullString
			var detail string
			if err := rows.Scan(&p.JobID, &p.Title, &p.Company, &p.ApplyURL, &p.Score, &p.Status, &p.Note, &at,
				&p.Platform, &p.RunStatus, &detail); err != nil {
				rows.Close()
				return nil, err
			}
			p.UpdatedAt, p.Detail = parseTS(at), json.RawMessage(detail)
			out = append(out, p)
		}
		if err := rows.Close(); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// ActivePauses lists the platforms paused now.
func (s *Store) ActivePauses(ctx context.Context) ([]Pause, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT platform, until, reason, at FROM platform_pauses WHERE until > ? ORDER BY until`, ts(s.now()))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Pause
	for rows.Next() {
		var p Pause
		var until, at sql.NullString
		if err := rows.Scan(&p.Platform, &until, &p.Reason, &at); err != nil {
			return nil, err
		}
		p.Until, p.At = parseTS(until), parseTS(at)
		out = append(out, p)
	}
	return out, rows.Err()
}

// Totals are the counts since the database was created.
type Totals struct {
	Since      time.Time // first job seen
	Jobs       int       // stored
	Matched    int       // passing the filter
	Applied    int       // status applied
	Submitted  int       // live attempts confirmed by the site
	DryRuns    int
	Failed     int // attempts that ended in an error
	NeedsInput int
	NeedsOwner int
	ByPlatform map[string]int // submitted per platform
}

// Totals counts jobs, matches and applications since the start.
func (s *Store) Totals(ctx context.Context) (Totals, error) {
	t := Totals{ByPlatform: map[string]int{}}
	var since sql.NullString
	if err := s.db.QueryRowContext(ctx, `SELECT MIN(first_seen), COUNT(*) FROM jobs`).Scan(&since, &t.Jobs); err != nil {
		return t, err
	}
	t.Since = parseTS(since)
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM scores WHERE passed = 1`).Scan(&t.Matched); err != nil {
		return t, err
	}
	if err := s.db.QueryRowContext(ctx, `SELECT
		COALESCE(SUM(status = 'applied'), 0), COALESCE(SUM(status = 'needs_input'), 0), COALESCE(SUM(status = 'needs_owner'), 0)
		FROM applications`).Scan(&t.Applied, &t.NeedsInput, &t.NeedsOwner); err != nil {
		return t, err
	}
	if err := s.db.QueryRowContext(ctx, `SELECT
		COALESCE(SUM(live = 0), 0), COALESCE(SUM(status = 'failed'), 0)
		FROM apply_runs`).Scan(&t.DryRuns, &t.Failed); err != nil {
		return t, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT platform, COUNT(*) FROM apply_runs WHERE live = 1 AND status = 'submitted' GROUP BY platform`)
	if err != nil {
		return t, err
	}
	defer rows.Close()
	for rows.Next() {
		var p string
		var n int
		if err := rows.Scan(&p, &n); err != nil {
			return t, err
		}
		t.ByPlatform[p] = n
		t.Submitted += n
	}
	return t, rows.Err()
}
