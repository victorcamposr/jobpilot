package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"strings"
	"time"
)

// inboxMigration (4) keeps the e-mails read from the mailbox that are about
// an application, with what they ask and the job they were linked to.
const inboxMigration = `CREATE TABLE inbox_messages (
		id          INTEGER PRIMARY KEY,
		msg_key     TEXT NOT NULL UNIQUE,
		job_id      INTEGER REFERENCES jobs(id) ON DELETE SET NULL,
		folder      TEXT NOT NULL DEFAULT '',
		sender      TEXT NOT NULL DEFAULT '',
		address     TEXT NOT NULL DEFAULT '',
		subject     TEXT NOT NULL DEFAULT '',
		received_at TEXT NOT NULL,
		platform    TEXT NOT NULL DEFAULT '',
		company     TEXT NOT NULL DEFAULT '',
		kind        TEXT NOT NULL,
		step        TEXT NOT NULL DEFAULT '',
		ask         TEXT NOT NULL DEFAULT '',
		link        TEXT NOT NULL DEFAULT '',
		deadline    TEXT NOT NULL DEFAULT '',
		decided_by  TEXT NOT NULL DEFAULT '',
		excerpt     TEXT NOT NULL DEFAULT '',
		seen_at     TEXT NOT NULL
	);
	CREATE INDEX inbox_messages_received ON inbox_messages(received_at);
	CREATE INDEX inbox_messages_job ON inbox_messages(job_id);`

// Kinds of an e-mail about an application.
const (
	MailConfirmation = "confirmation"
	MailRejection    = "rejection"
	MailNextStep     = "next_step"
	MailOther        = "other"
)

// InboxMessage is an e-mail about an application.
type InboxMessage struct {
	ID         int64
	Key        string // MailKey of sender, subject and time
	JobID      int64  // 0: not linked to a job
	Folder     string
	Sender     string // display name
	Address    string // e-mail address
	Subject    string
	ReceivedAt time.Time
	Platform   string // greenhouse, ashby, lever, inhire, gupy, linkedin or empty
	Company    string
	Kind       string // Mail* constant
	Step       string // next_step only: form, test, schedule, document or other
	Ask        string // what the e-mail asks for, in its own words
	Link       string
	Deadline   string
	DecidedBy  string // rule or llm
	Excerpt    string // start of the text, for a later look
	SeenAt     time.Time

	// Filled by the read queries.
	Title string // job title, when linked
}

// MailKey identifies an e-mail across runs: Outlook shows the time to the
// minute, so sender, subject and minute make the key.
func MailKey(address, subject string, at time.Time) string {
	h := sha256.Sum256([]byte(strings.ToLower(strings.TrimSpace(address)) + "\x00" +
		strings.Join(strings.Fields(subject), " ") + "\x00" + at.UTC().Truncate(time.Minute).Format(time.RFC3339)))
	return hex.EncodeToString(h[:12])
}

// InboxKnown reports whether the e-mail with this key was stored before.
func (s *Store) InboxKnown(ctx context.Context, key string) (bool, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM inbox_messages WHERE msg_key = ?`, key).Scan(&n)
	return n > 0, err
}

// SaveInboxMessage stores an e-mail once; created is false when the key was
// already there (the stored row is kept as it was).
func (s *Store) SaveInboxMessage(ctx context.Context, m InboxMessage) (id int64, created bool, err error) {
	if m.Key == "" {
		m.Key = MailKey(m.Address, m.Subject, m.ReceivedAt)
	}
	if m.Kind == "" {
		m.Kind = MailOther
	}
	var job any
	if m.JobID > 0 {
		job = m.JobID
	}
	seen := m.SeenAt
	if seen.IsZero() {
		seen = s.now()
	}
	res, err := s.db.ExecContext(ctx, `
		INSERT INTO inbox_messages (msg_key, job_id, folder, sender, address, subject, received_at, platform, company,
			kind, step, ask, link, deadline, decided_by, excerpt, seen_at)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT (msg_key) DO NOTHING`,
		m.Key, job, m.Folder, m.Sender, m.Address, m.Subject, ts(m.ReceivedAt), m.Platform, m.Company,
		m.Kind, m.Step, m.Ask, m.Link, m.Deadline, m.DecidedBy, m.Excerpt, ts(seen))
	if err != nil {
		return 0, false, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		err := s.db.QueryRowContext(ctx, `SELECT id FROM inbox_messages WHERE msg_key = ?`, m.Key).Scan(&id)
		return id, false, err
	}
	id, err = res.LastInsertId()
	return id, true, err
}

const inboxColumns = `m.id, m.msg_key, COALESCE(m.job_id, 0), m.folder, m.sender, m.address, m.subject, m.received_at,
	m.platform, m.company, m.kind, m.step, m.ask, m.link, m.deadline, m.decided_by, m.excerpt, m.seen_at, COALESCE(j.title, '')`

func (s *Store) inboxQuery(ctx context.Context, where string, args ...any) ([]InboxMessage, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+inboxColumns+` FROM inbox_messages m LEFT JOIN jobs j ON j.id = m.job_id
		WHERE `+where+` ORDER BY m.received_at, m.id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []InboxMessage
	for rows.Next() {
		var m InboxMessage
		var rec, seen sql.NullString
		if err := rows.Scan(&m.ID, &m.Key, &m.JobID, &m.Folder, &m.Sender, &m.Address, &m.Subject, &rec,
			&m.Platform, &m.Company, &m.Kind, &m.Step, &m.Ask, &m.Link, &m.Deadline, &m.DecidedBy, &m.Excerpt, &seen, &m.Title); err != nil {
			return nil, err
		}
		m.ReceivedAt, m.SeenAt = parseTS(rec), parseTS(seen)
		out = append(out, m)
	}
	return out, rows.Err()
}

// InboxReceivedSince lists the stored e-mails received at or after since,
// oldest first.
func (s *Store) InboxReceivedSince(ctx context.Context, since time.Time) ([]InboxMessage, error) {
	return s.inboxQuery(ctx, `m.received_at >= ?`, ts(since))
}

// InboxSeenBetween lists the e-mails first read in [from, to), oldest first.
func (s *Store) InboxSeenBetween(ctx context.Context, from, to time.Time) ([]InboxMessage, error) {
	return s.inboxQuery(ctx, `m.seen_at >= ? AND m.seen_at < ?`, ts(from), ts(to))
}

// AppliedJob is a job an e-mail may answer: one with an application row,
// in any status (an e-mail may confirm an application made by hand).
type AppliedJob struct {
	JobID     int64
	Company   string
	Title     string
	ApplyURL  string
	Platform  string // of the latest apply attempt, empty without one
	Status    Status
	Note      string
	UpdatedAt time.Time
}

// AppliedJobs lists the jobs e-mails are matched against, the most
// recently updated first.
func (s *Store) AppliedJobs(ctx context.Context) ([]AppliedJob, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT a.job_id, j.company, j.title, j.apply_url, COALESCE(r.platform, ''), a.status, a.note, a.updated_at
		FROM applications a
		JOIN jobs j ON j.id = a.job_id
		LEFT JOIN apply_runs r ON r.id = (SELECT MAX(id) FROM apply_runs WHERE job_id = a.job_id)
		ORDER BY a.updated_at DESC, a.job_id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AppliedJob
	for rows.Next() {
		var a AppliedJob
		var st string
		var at sql.NullString
		if err := rows.Scan(&a.JobID, &a.Company, &a.Title, &a.ApplyURL, &a.Platform, &st, &a.Note, &at); err != nil {
			return nil, err
		}
		a.Status, a.UpdatedAt = Status(st), parseTS(at)
		out = append(out, a)
	}
	return out, rows.Err()
}

// Application returns the status and note of a job's application.
func (s *Store) Application(ctx context.Context, jobID int64) (Status, string, error) {
	var st, note string
	err := s.db.QueryRowContext(ctx, `SELECT status, note FROM applications WHERE job_id = ?`, jobID).Scan(&st, &note)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", ErrNotFound
	}
	return Status(st), note, err
}
