// Package store keeps jobs, scores, applications and the call log in SQLite
// (modernc.org/sqlite, no cgo).
package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"

	_ "modernc.org/sqlite" // database/sql driver "sqlite"

	"github.com/victorcamposr/jobpilot/internal/source"
)

// Status of an application.
type Status string

const (
	StatusNew        Status = "new"
	StatusSkipped    Status = "skipped"
	StatusTailored   Status = "tailored"
	StatusNeedsInput Status = "needs_input"
	StatusApplied    Status = "applied"
	StatusFailed     Status = "failed"
	StatusPaused     Status = "paused"
	// StatusNeedsOwner: the form is filled but a step only the owner can
	// do (an e-mail code with no mailbox) holds the submission.
	StatusNeedsOwner Status = "needs_owner"
)

// Valid reports whether s is a known status.
func (s Status) Valid() bool {
	switch s {
	case StatusNew, StatusSkipped, StatusTailored, StatusNeedsInput, StatusApplied, StatusFailed, StatusPaused, StatusNeedsOwner:
		return true
	}
	return false
}

// ErrNotFound is returned when a job id does not exist.
var ErrNotFound = errors.New("not found")

// Store is the jobpilot database.
type Store struct {
	db  *sql.DB
	now func() time.Time
}

// Open opens (creating if needed) the database at path and migrates it.
func Open(ctx context.Context, path string) (*Store, error) {
	dsn := "file:" + path + "?_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)&_pragma=journal_mode(WAL)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1) // one writer; SQLite serializes anyway
	s := &Store{db: db, now: func() time.Time { return time.Now().UTC() }}
	if err := s.migrate(ctx); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

// Close closes the database.
func (s *Store) Close() error { return s.db.Close() }

// migrations run in order; the index of the last one applied is kept in
// PRAGMA user_version. Never edit a released migration: append a new one.
var migrations = []string{
	`CREATE TABLE jobs (
		id           INTEGER PRIMARY KEY,
		url_key      TEXT NOT NULL UNIQUE,
		title_key    TEXT NOT NULL,
		source       TEXT NOT NULL,
		external_id  TEXT NOT NULL,
		company      TEXT NOT NULL,
		title        TEXT NOT NULL,
		location     TEXT NOT NULL DEFAULT '',
		remote       INTEGER NOT NULL DEFAULT 0,
		countries    TEXT NOT NULL DEFAULT '[]',
		tags         TEXT NOT NULL DEFAULT '[]',
		description  TEXT NOT NULL DEFAULT '',
		apply_url    TEXT NOT NULL,
		posted_at    TEXT,
		salary       TEXT NOT NULL DEFAULT '',
		contract     TEXT NOT NULL DEFAULT '',
		local_company INTEGER NOT NULL DEFAULT 0,
		raw          TEXT,
		first_seen   TEXT NOT NULL,
		last_seen    TEXT NOT NULL
	);
	CREATE INDEX jobs_title_key ON jobs(title_key);

	CREATE TABLE job_sources (
		source      TEXT NOT NULL,
		external_id TEXT NOT NULL,
		job_id      INTEGER NOT NULL REFERENCES jobs(id) ON DELETE CASCADE,
		apply_url   TEXT NOT NULL,
		last_seen   TEXT NOT NULL,
		PRIMARY KEY (source, external_id)
	);
	CREATE INDEX job_sources_job ON job_sources(job_id);

	CREATE TABLE scores (
		job_id    INTEGER PRIMARY KEY REFERENCES jobs(id) ON DELETE CASCADE,
		passed    INTEGER NOT NULL,
		reason    TEXT NOT NULL DEFAULT '',
		score     INTEGER NOT NULL DEFAULT 0,
		detail    TEXT NOT NULL DEFAULT '{}',
		gaps      TEXT NOT NULL DEFAULT '[]',
		scored_at TEXT NOT NULL
	);

	CREATE TABLE applications (
		job_id     INTEGER PRIMARY KEY REFERENCES jobs(id) ON DELETE CASCADE,
		status     TEXT NOT NULL CHECK (status IN ('new','skipped','tailored','needs_input','applied','failed','paused')),
		note       TEXT NOT NULL DEFAULT '',
		updated_at TEXT NOT NULL
	);
	CREATE INDEX applications_status ON applications(status);

	CREATE TABLE events (
		id      INTEGER PRIMARY KEY,
		job_id  INTEGER REFERENCES jobs(id) ON DELETE CASCADE,
		kind    TEXT NOT NULL,
		message TEXT NOT NULL DEFAULT '',
		at      TEXT NOT NULL
	);
	CREATE INDEX events_job ON events(job_id);

	CREATE TABLE source_calls (
		id     INTEGER PRIMARY KEY,
		source TEXT NOT NULL,
		at     TEXT NOT NULL,
		status TEXT NOT NULL,
		jobs   INTEGER NOT NULL DEFAULT 0,
		error  TEXT NOT NULL DEFAULT ''
	);
	CREATE INDEX source_calls_source_at ON source_calls(source, at);`,

	// 2: apply guard (platform pauses) and the log of apply attempts.
	`CREATE TABLE platform_pauses (
		platform TEXT PRIMARY KEY,
		until    TEXT NOT NULL,
		reason   TEXT NOT NULL DEFAULT '',
		at       TEXT NOT NULL
	);

	CREATE TABLE apply_runs (
		id         INTEGER PRIMARY KEY,
		job_id     INTEGER REFERENCES jobs(id) ON DELETE CASCADE,
		platform   TEXT NOT NULL,
		live       INTEGER NOT NULL,
		status     TEXT NOT NULL,
		detail     TEXT NOT NULL DEFAULT '{}',
		screenshot TEXT NOT NULL DEFAULT '',
		at         TEXT NOT NULL
	);
	CREATE INDEX apply_runs_platform_at ON apply_runs(platform, at);
	CREATE INDEX apply_runs_job ON apply_runs(job_id);`,

	// 3: the needs_owner status (SQLite cannot change a CHECK in place).
	`CREATE TABLE applications_v3 (
		job_id     INTEGER PRIMARY KEY REFERENCES jobs(id) ON DELETE CASCADE,
		status     TEXT NOT NULL CHECK (status IN ('new','skipped','tailored','needs_input','applied','failed','paused','needs_owner')),
		note       TEXT NOT NULL DEFAULT '',
		updated_at TEXT NOT NULL
	);
	INSERT INTO applications_v3 (job_id, status, note, updated_at) SELECT job_id, status, note, updated_at FROM applications;
	DROP TABLE applications;
	ALTER TABLE applications_v3 RENAME TO applications;
	CREATE INDEX applications_status ON applications(status);`,

	// 4: e-mails about applications (inbox.go).
	inboxMigration,

	// 5: what jobpilot does about an e-mail, and what came of it (inbox.go).
	inboxActionMigration,

	// 6: run.per_company used to skip for good the other jobs of a company;
	// now each run decides again. The next score makes them new.
	`UPDATE applications SET note = '' WHERE status = 'skipped' AND note LIKE 'not a fit: one job per company: kept #%'`,

	// 7: e-mails read and found to be about no application (inbox.go).
	inboxSeenMigration,

	// 8: the search that found a posting, to tell the queries that pay off.
	`ALTER TABLE job_sources ADD COLUMN query TEXT NOT NULL DEFAULT ''`,
}

func (s *Store) migrate(ctx context.Context) error {
	var v int
	if err := s.db.QueryRowContext(ctx, `PRAGMA user_version`).Scan(&v); err != nil {
		return err
	}
	for i := v; i < len(migrations); i++ {
		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, migrations[i]); err != nil {
			tx.Rollback()
			return fmt.Errorf("migration %d: %w", i+1, err)
		}
		if _, err := tx.ExecContext(ctx, fmt.Sprintf(`PRAGMA user_version = %d`, i+1)); err != nil {
			tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}

func ts(t time.Time) string { return t.UTC().Format(time.RFC3339) }

func parseTS(s sql.NullString) time.Time {
	if !s.Valid {
		return time.Time{}
	}
	t, _ := time.Parse(time.RFC3339, s.String)
	return t
}

// trackingParams are dropped from apply URLs before they are compared.
var trackingParams = regexp.MustCompile(`^(utm_.*|ref|referrer|source|src|gh_src|lever-source.*|lever-origin|lever-via)$`)

// CanonicalURL normalizes an apply URL so the same posting reached through
// different links compares equal: lower-case host without "www.", no
// fragment, no tracking parameters, no trailing slash or "/apply".
func CanonicalURL(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return strings.ToLower(strings.TrimSpace(raw))
	}
	u.Scheme = "https"
	u.Host = strings.TrimPrefix(strings.ToLower(u.Host), "www.")
	u.Fragment = ""
	u.User = nil
	q := u.Query()
	for k := range q {
		if trackingParams.MatchString(strings.ToLower(k)) {
			q.Del(k)
		}
	}
	u.RawQuery = q.Encode() // sorted by key
	p := strings.TrimRight(u.Path, "/")
	p = strings.TrimSuffix(p, "/apply")
	u.Path = p
	u.RawPath = ""
	return u.String()
}

var (
	nonAlnum       = regexp.MustCompile(`[^a-z0-9]+`)
	companySuffix  = regexp.MustCompile(`\b(inc|llc|ltd|ltda|limited|corp|corporation|co|s ?a|gmbh|plc|me|eireli)$`)
	titleNoise     = regexp.MustCompile(`\b(remote|remoto|100 remoto|hybrid|hibrido)\b`)
	accentReplacer = strings.NewReplacer(
		"á", "a", "à", "a", "â", "a", "ã", "a", "ä", "a",
		"é", "e", "è", "e", "ê", "e", "ë", "e",
		"í", "i", "ì", "i", "î", "i", "ï", "i",
		"ó", "o", "ò", "o", "ô", "o", "õ", "o", "ö", "o",
		"ú", "u", "ù", "u", "û", "u", "ü", "u",
		"ç", "c", "ñ", "n",
	)
)

// fold lower-cases s, drops Portuguese and Spanish accents and keeps only
// letters and digits separated by single spaces.
func fold(s string) string {
	out := accentReplacer.Replace(strings.ToLower(s))
	return strings.TrimSpace(nonAlnum.ReplaceAllString(out, " "))
}

// TitleKey hashes the normalized company and title, to merge the same job
// posted on two boards.
func TitleKey(company, title string) string {
	c := fold(company)
	for {
		n := strings.TrimSpace(companySuffix.ReplaceAllString(c, ""))
		if n == c {
			break
		}
		c = n
	}
	t := strings.Join(strings.Fields(titleNoise.ReplaceAllString(fold(title), " ")), " ")
	sum := sha256.Sum256([]byte(c + "|" + t))
	return hex.EncodeToString(sum[:12])
}

func jsonList(xs []string) string {
	if xs == nil {
		xs = []string{}
	}
	b, _ := json.Marshal(xs)
	return string(b)
}

// UpsertJob stores a job and returns its id and whether it is new. A job
// already known by (source, external id), by canonical apply URL, or by
// company and title from another source is updated instead of duplicated.
// Running it twice with the same job changes nothing but last_seen.
func (s *Store) UpsertJob(ctx context.Context, j source.Job) (id int64, created bool, err error) {
	if j.Source == "" || j.ExternalID == "" || j.ApplyURL == "" {
		return 0, false, fmt.Errorf("job needs source, external id and apply url: %+v", j)
	}
	now := ts(s.now())
	urlKey := CanonicalURL(j.ApplyURL)
	titleKey := TitleKey(j.Company, j.Title)

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, false, err
	}
	defer tx.Rollback()

	err = tx.QueryRowContext(ctx, `SELECT job_id FROM job_sources WHERE source = ? AND external_id = ?`, j.Source, j.ExternalID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		err = tx.QueryRowContext(ctx, `SELECT id FROM jobs WHERE url_key = ?`, urlKey).Scan(&id)
	}
	if errors.Is(err, sql.ErrNoRows) {
		// Same company and title on another board. Two postings with the same
		// title on one board are different openings and stay apart.
		err = tx.QueryRowContext(ctx, `
			SELECT j.id FROM jobs j
			WHERE j.title_key = ?
			  AND NOT EXISTS (SELECT 1 FROM job_sources s WHERE s.job_id = j.id AND s.source = ?)
			ORDER BY j.id LIMIT 1`, titleKey, j.Source).Scan(&id)
	}
	var posted any
	if !j.PostedAt.IsZero() {
		posted = ts(j.PostedAt)
	}
	switch {
	case errors.Is(err, sql.ErrNoRows):
		res, err := tx.ExecContext(ctx, `
			INSERT INTO jobs (url_key, title_key, source, external_id, company, title, location, remote,
				countries, tags, description, apply_url, posted_at, salary, contract, local_company, raw, first_seen, last_seen)
			VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
			urlKey, titleKey, j.Source, j.ExternalID, j.Company, j.Title, j.Location, j.Remote,
			jsonList(j.Countries), jsonList(j.Tags), j.Description, j.ApplyURL, posted, j.Salary, j.Contract,
			j.LocalCompany, string(j.Raw), now, now)
		if err != nil {
			return 0, false, err
		}
		if id, err = res.LastInsertId(); err != nil {
			return 0, false, err
		}
		created = true
		if _, err := tx.ExecContext(ctx, `INSERT INTO events (job_id, kind, message, at) VALUES (?, 'job_found', ?, ?)`, id, j.Source, now); err != nil {
			return 0, false, err
		}
	case err != nil:
		return 0, false, err
	default:
		// The source that first found the job owns its fields; another board
		// only refreshes last_seen and may fill what the owner left empty.
		if _, err := tx.ExecContext(ctx, `
			UPDATE jobs SET
				company = CASE WHEN source = ? THEN ? ELSE company END,
				title = CASE WHEN source = ? THEN ? ELSE title END,
				location = CASE WHEN source = ? OR location = '' THEN ? ELSE location END,
				remote = CASE WHEN source = ? THEN ? ELSE remote END,
				countries = CASE WHEN source = ? THEN ? ELSE countries END,
				tags = CASE WHEN source = ? THEN ? ELSE tags END,
				description = CASE WHEN source = ? OR description = '' THEN ? ELSE description END,
				posted_at = CASE WHEN source = ? THEN ? ELSE posted_at END,
				salary = CASE WHEN source = ? OR salary = '' THEN ? ELSE salary END,
				contract = CASE WHEN source = ? OR contract = '' THEN ? ELSE contract END,
				local_company = local_company OR ?,
				raw = CASE WHEN source = ? THEN ? ELSE raw END,
				last_seen = ?
			WHERE id = ?`,
			j.Source, j.Company, j.Source, j.Title, j.Source, j.Location, j.Source, j.Remote,
			j.Source, jsonList(j.Countries), j.Source, jsonList(j.Tags), j.Source, j.Description,
			j.Source, posted, j.Source, j.Salary, j.Source, j.Contract, j.LocalCompany,
			j.Source, string(j.Raw), now, id); err != nil {
			return 0, false, err
		}
		// A job board that only links to its own page loses the apply link
		// to the employer's form when another source brings it.
		if !AggregatorURL(j.ApplyURL) {
			if _, err := tx.ExecContext(ctx, `UPDATE jobs SET apply_url = ? WHERE id = ? AND (`+aggregatorSQL+`)`, j.ApplyURL, id); err != nil {
				return 0, false, err
			}
		}
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO job_sources (source, external_id, job_id, apply_url, last_seen, query) VALUES (?,?,?,?,?,?)
		ON CONFLICT (source, external_id) DO UPDATE SET apply_url = excluded.apply_url, last_seen = excluded.last_seen`,
		j.Source, j.ExternalID, id, j.ApplyURL, now, j.Query); err != nil {
		return 0, false, err
	}
	return id, created, tx.Commit()
}

// QueryYield is what a search of a source has given since it is recorded.
type QueryYield struct {
	Read   int // postings it opened
	Passed int // of them, the ones that pass the filter now
	Good   int // passing with at least the asked score
	Sent   int // applied to
}

// QueryYields adds up the postings of a source by the search that found them
// first.
func (s *Store) QueryYields(ctx context.Context, src string, minScore int) (map[string]QueryYield, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT js.query, COUNT(*), COALESCE(SUM(sc.passed), 0), COALESCE(SUM(sc.passed AND sc.score >= ?), 0),
			COALESCE(SUM(a.status IN ('applied', 'needs_owner')), 0)
		FROM job_sources js
		LEFT JOIN scores sc ON sc.job_id = js.job_id
		LEFT JOIN applications a ON a.job_id = js.job_id
		WHERE js.source = ? AND js.query != ''
		GROUP BY js.query`, minScore, src)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]QueryYield{}
	for rows.Next() {
		var q string
		var y QueryYield
		if err := rows.Scan(&q, &y.Read, &y.Passed, &y.Good, &y.Sent); err != nil {
			return nil, err
		}
		out[q] = y
	}
	return out, rows.Err()
}

// aggregatorHosts list job boards whose apply link is their own posting
// page, not the employer's form.
var aggregatorHosts = []string{"himalayas.app", "weworkremotely.com", "remoteok.com", "remotive.com", "jobicy.com"}

var aggregatorSQL = func() string {
	var parts []string
	for _, h := range aggregatorHosts {
		parts = append(parts, "apply_url LIKE 'https://"+h+"/%' OR apply_url LIKE 'https://www."+h+"/%'")
	}
	return strings.Join(parts, " OR ")
}()

// AggregatorURL reports whether an apply link is a job board's own page.
func AggregatorURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	h := strings.TrimPrefix(u.Hostname(), "www.")
	for _, a := range aggregatorHosts {
		if h == a {
			return true
		}
	}
	return false
}

// JobRecord is a stored job.
type JobRecord struct {
	ID int64
	source.Job
	Sources   []string // every board the job was seen on
	FirstSeen time.Time
	LastSeen  time.Time
}

const jobColumns = `j.id, j.source, j.external_id, j.company, j.title, j.location, j.remote, j.countries, j.tags,
	j.description, j.apply_url, j.posted_at, j.salary, j.contract, j.local_company, j.raw, j.first_seen, j.last_seen,
	(SELECT group_concat(source, ',') FROM (SELECT DISTINCT source FROM job_sources WHERE job_id = j.id ORDER BY source))`

func scanJob(sc interface{ Scan(...any) error }) (JobRecord, error) {
	var r JobRecord
	var countries, tags string
	var posted, first, last, srcs, raw sql.NullString
	if err := sc.Scan(&r.ID, &r.Source, &r.ExternalID, &r.Company, &r.Title, &r.Location, &r.Remote, &countries, &tags,
		&r.Description, &r.ApplyURL, &posted, &r.Salary, &r.Contract, &r.LocalCompany, &raw, &first, &last, &srcs); err != nil {
		return r, err
	}
	_ = json.Unmarshal([]byte(countries), &r.Countries)
	_ = json.Unmarshal([]byte(tags), &r.Tags)
	r.PostedAt, r.FirstSeen, r.LastSeen = parseTS(posted), parseTS(first), parseTS(last)
	if raw.Valid && raw.String != "" {
		r.Raw = json.RawMessage(raw.String)
	}
	if srcs.Valid && srcs.String != "" {
		r.Sources = strings.Split(srcs.String, ",")
	}
	return r, nil
}

// Job returns one job.
func (s *Store) Job(ctx context.Context, id int64) (JobRecord, error) {
	r, err := scanJob(s.db.QueryRowContext(ctx, `SELECT `+jobColumns+` FROM jobs j WHERE j.id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return r, fmt.Errorf("job %d: %w", id, ErrNotFound)
	}
	return r, err
}

// Jobs returns every job, oldest first.
func (s *Store) Jobs(ctx context.Context) ([]JobRecord, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+jobColumns+` FROM jobs j ORDER BY j.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []JobRecord
	for rows.Next() {
		r, err := scanJob(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// Score is the stored result of matching a job against the profile.
type Score struct {
	JobID    int64
	Passed   bool
	Reason   string
	Score    int
	Detail   json.RawMessage
	Gaps     []string
	ScoredAt time.Time
}

// NotAFitPrefix starts the note of a job skipped by hand (jobpilot skip).
const NotAFitPrefix = "not a fit: "

// SaveScore stores the score of a job and keeps its application status in
// line: a job that passes the filter is "new", one that does not is
// "skipped". Any other status was set by a later step and is left alone.
func (s *Store) SaveScore(ctx context.Context, sc Score) error {
	return s.SaveScores(ctx, []Score{sc})
}

// SaveScores is SaveScore for many jobs, in one transaction.
func (s *Store) SaveScores(ctx context.Context, scs []Score) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := ts(s.now())
	for _, sc := range scs {
		if err := saveScore(ctx, tx, sc, now); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func saveScore(ctx context.Context, tx *sql.Tx, sc Score, now string) error {
	detail := string(sc.Detail)
	if detail == "" {
		detail = "{}"
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO scores (job_id, passed, reason, score, detail, gaps, scored_at) VALUES (?,?,?,?,?,?,?)
		ON CONFLICT (job_id) DO UPDATE SET passed = excluded.passed, reason = excluded.reason, score = excluded.score,
			detail = excluded.detail, gaps = excluded.gaps, scored_at = excluded.scored_at`,
		sc.JobID, sc.Passed, sc.Reason, sc.Score, detail, jsonList(sc.Gaps), now); err != nil {
		return err
	}
	want := StatusSkipped
	if sc.Passed {
		want = StatusNew
	}
	var cur string
	var note sql.NullString
	err := tx.QueryRowContext(ctx, `SELECT status, note FROM applications WHERE job_id = ?`, sc.JobID).Scan(&cur, &note)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		if _, err := tx.ExecContext(ctx, `INSERT INTO applications (job_id, status, updated_at) VALUES (?,?,?)`, sc.JobID, want, now); err != nil {
			return err
		}
	case err != nil:
		return err
	case Status(cur) == StatusSkipped && strings.HasPrefix(note.String, NotAFitPrefix):
		// Skipped by hand (jobpilot skip): a new score never brings it back.
	case (Status(cur) == StatusNew || Status(cur) == StatusSkipped) && Status(cur) != want:
		if _, err := tx.ExecContext(ctx, `UPDATE applications SET status = ?, updated_at = ? WHERE job_id = ?`, want, now, sc.JobID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO events (job_id, kind, message, at) VALUES (?, 'status', ?, ?)`,
			sc.JobID, cur+" -> "+string(want), now); err != nil {
			return err
		}
	}
	return nil
}

// GetScore returns the stored score of a job.
func (s *Store) GetScore(ctx context.Context, jobID int64) (Score, error) {
	sc := Score{JobID: jobID}
	var detail, gaps string
	var at sql.NullString
	err := s.db.QueryRowContext(ctx, `SELECT passed, reason, score, detail, gaps, scored_at FROM scores WHERE job_id = ?`, jobID).
		Scan(&sc.Passed, &sc.Reason, &sc.Score, &detail, &gaps, &at)
	if errors.Is(err, sql.ErrNoRows) {
		return sc, fmt.Errorf("score of job %d: %w", jobID, ErrNotFound)
	}
	if err != nil {
		return sc, err
	}
	sc.Detail = json.RawMessage(detail)
	_ = json.Unmarshal([]byte(gaps), &sc.Gaps)
	sc.ScoredAt = parseTS(at)
	return sc, nil
}

// SetStatus changes the application status of a job.
func (s *Store) SetStatus(ctx context.Context, jobID int64, st Status, note string) error {
	if !st.Valid() {
		return fmt.Errorf("unknown status %q", st)
	}
	now := ts(s.now())
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO applications (job_id, status, note, updated_at) VALUES (?,?,?,?)
		ON CONFLICT (job_id) DO UPDATE SET status = excluded.status, note = excluded.note, updated_at = excluded.updated_at`,
		jobID, st, note, now); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO events (job_id, kind, message, at) VALUES (?, 'status', ?, ?)`, jobID, string(st), now); err != nil {
		return err
	}
	return tx.Commit()
}

// SetApplyURL replaces the apply URL of a job (a short link resolved to
// the page it leads to). The URL key used for deduplication is kept.
func (s *Store) SetApplyURL(ctx context.Context, jobID int64, applyURL string) error {
	res, err := s.db.ExecContext(ctx, `UPDATE jobs SET apply_url = ? WHERE id = ?`, applyURL, jobID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("job %d not found", jobID)
	}
	return nil
}

// ListFilter selects rows for List.
type ListFilter struct {
	MinScore int
	Status   Status // empty: any
	All      bool   // include jobs that failed the filter
}

// ListRow is one line of the job list.
type ListRow struct {
	ID       int64
	Score    int
	Passed   bool
	Reason   string
	Status   Status
	Company  string
	Title    string
	Location string
	Source   string
	PostedAt time.Time
}

// List returns scored jobs, best score first.
func (s *Store) List(ctx context.Context, f ListFilter) ([]ListRow, error) {
	q := `SELECT j.id, sc.score, sc.passed, sc.reason, COALESCE(a.status, ''), j.company, j.title, j.location, j.source, j.posted_at
		FROM jobs j JOIN scores sc ON sc.job_id = j.id LEFT JOIN applications a ON a.job_id = j.id
		WHERE sc.score >= ?`
	args := []any{f.MinScore}
	if !f.All {
		q += ` AND sc.passed = 1`
	}
	if f.Status != "" {
		q += ` AND a.status = ?`
		args = append(args, f.Status)
	}
	q += ` ORDER BY sc.passed DESC, sc.score DESC, j.posted_at DESC, j.id`
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ListRow
	for rows.Next() {
		var r ListRow
		var st string
		var posted sql.NullString
		if err := rows.Scan(&r.ID, &r.Score, &r.Passed, &r.Reason, &st, &r.Company, &r.Title, &r.Location, &r.Source, &posted); err != nil {
			return nil, err
		}
		r.Status = Status(st)
		r.PostedAt = parseTS(posted)
		out = append(out, r)
	}
	return out, rows.Err()
}

// GapCount is how often a missing skill shows up in matched jobs.
type GapCount struct {
	Term string
	Jobs int
}

// GapCounts aggregates the gaps of every job that passed the filter.
func (s *Store) GapCounts(ctx context.Context) ([]GapCount, int, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT gaps FROM scores WHERE passed = 1`)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	counts := map[string]int{}
	jobs := 0
	for rows.Next() {
		var g string
		if err := rows.Scan(&g); err != nil {
			return nil, 0, err
		}
		jobs++
		var terms []string
		_ = json.Unmarshal([]byte(g), &terms)
		for _, t := range terms {
			counts[t]++
		}
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	out := make([]GapCount, 0, len(counts))
	for t, n := range counts {
		out = append(out, GapCount{Term: t, Jobs: n})
	}
	sort.Slice(out, func(i, k int) bool {
		if out[i].Jobs != out[k].Jobs {
			return out[i].Jobs > out[k].Jobs
		}
		return out[i].Term < out[k].Term
	})
	return out, jobs, nil
}

// RecordCall logs one fetch of a source.
func (s *Store) RecordCall(ctx context.Context, src string, at time.Time, status string, jobs int, errText string) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO source_calls (source, at, status, jobs, error) VALUES (?,?,?,?,?)`,
		src, ts(at), status, jobs, errText)
	return err
}

// CallsSince counts the calls that reached the source (skipped ones do not
// count) after since. It implements source.CallLog.
func (s *Store) CallsSince(ctx context.Context, src string, since time.Time) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM source_calls WHERE source = ? AND at > ? AND status != 'skipped'`,
		src, ts(since)).Scan(&n)
	return n, err
}

// KnownSourceJob reports whether the source already listed the job with
// this external id, and refreshes its last_seen when it did.
func (s *Store) KnownSourceJob(ctx context.Context, src, externalID string) (bool, error) {
	res, err := s.db.ExecContext(ctx, `UPDATE job_sources SET last_seen = ? WHERE source = ? AND external_id = ?`,
		ts(s.now()), src, externalID)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err != nil || n == 0 {
		return false, err
	}
	_, err = s.db.ExecContext(ctx, `UPDATE jobs SET last_seen = ? WHERE id = (SELECT job_id FROM job_sources WHERE source = ? AND external_id = ?)`,
		ts(s.now()), src, externalID)
	return true, err
}
