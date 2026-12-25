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

// inboxActionMigration (5) adds what jobpilot does about an e-mail
// (confirm, owner, ignore) and, for the links it opens, what came of it.
const inboxActionMigration = `ALTER TABLE inbox_messages ADD COLUMN action TEXT NOT NULL DEFAULT '';
	ALTER TABLE inbox_messages ADD COLUMN action_reason TEXT NOT NULL DEFAULT '';
	ALTER TABLE inbox_messages ADD COLUMN action_result TEXT NOT NULL DEFAULT '';
	ALTER TABLE inbox_messages ADD COLUMN action_note TEXT NOT NULL DEFAULT '';
	ALTER TABLE inbox_messages ADD COLUMN action_shot TEXT NOT NULL DEFAULT '';
	ALTER TABLE inbox_messages ADD COLUMN acted_at TEXT;
	CREATE INDEX inbox_messages_action ON inbox_messages(action, action_result);`

// Actions on an e-mail, and the results of the confirm action.
const (
	ActionConfirm = "confirm" // a confirmation link jobpilot opens itself
	ActionOwner   = "owner"   // only the owner can do it
	ActionIgnore  = "ignore"  // not worth the owner's time

	ActResultDone   = "done"   // the link was opened and nothing more is asked
	ActResultOwner  = "owner"  // opened, but the page asks for more
	ActResultFailed = "failed" // the page did not open
)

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

	Action       string // Action* constant, empty when there is nothing to do
	ActionReason string // why, in a few English words
	ActionResult string // confirm only: ActResult*, empty until acted on
	ActionNote   string // what happened on the page
	ActionShot   string // screenshot of the page, relative to the data dir
	ActedAt      time.Time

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

// inboxSeenMigration (7) remembers the e-mails read and dropped, by key only:
// without it each run opened them again and asked the LLM again.
const inboxSeenMigration = `CREATE TABLE inbox_seen (
		msg_key TEXT PRIMARY KEY,
		seen_at TEXT NOT NULL
	);`

// InboxKnown reports whether the e-mail with this key was stored before.
func (s *Store) InboxKnown(ctx context.Context, key string) (bool, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM inbox_messages WHERE msg_key = ?`, key).Scan(&n)
	return n > 0, err
}

// InboxDropped reports whether an earlier run read the e-mail with this key
// and found it to be about no application.
func (s *Store) InboxDropped(ctx context.Context, key string) (bool, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM inbox_seen WHERE msg_key = ?`, key).Scan(&n)
	return n > 0, err
}

// DropInboxMessage marks an e-mail as read and about no application.
func (s *Store) DropInboxMessage(ctx context.Context, key string) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO inbox_seen (msg_key, seen_at) VALUES (?, ?) ON CONFLICT (msg_key) DO NOTHING`, key, ts(s.now()))
	return err
}

// LinkInboxMessage links a stored e-mail that had no application to one; ok
// is false when it was already linked.
func (s *Store) LinkInboxMessage(ctx context.Context, key string, jobID int64, company string) (ok bool, err error) {
	res, err := s.db.ExecContext(ctx, `UPDATE inbox_messages SET job_id = ?, company = ? WHERE msg_key = ? AND job_id IS NULL`, jobID, company, key)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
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
			kind, step, ask, link, deadline, decided_by, excerpt, seen_at, action, action_reason)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT (msg_key) DO NOTHING`,
		m.Key, job, m.Folder, m.Sender, m.Address, m.Subject, ts(m.ReceivedAt), m.Platform, m.Company,
		m.Kind, m.Step, m.Ask, m.Link, m.Deadline, m.DecidedBy, m.Excerpt, ts(seen), m.Action, m.ActionReason)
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
	m.platform, m.company, m.kind, m.step, m.ask, m.link, m.deadline, m.decided_by, m.excerpt, m.seen_at, COALESCE(j.title, ''),
	m.action, m.action_reason, m.action_result, m.action_note, m.action_shot, m.acted_at`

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
		var rec, seen, acted sql.NullString
		if err := rows.Scan(&m.ID, &m.Key, &m.JobID, &m.Folder, &m.Sender, &m.Address, &m.Subject, &rec,
			&m.Platform, &m.Company, &m.Kind, &m.Step, &m.Ask, &m.Link, &m.Deadline, &m.DecidedBy, &m.Excerpt, &seen, &m.Title,
			&m.Action, &m.ActionReason, &m.ActionResult, &m.ActionNote, &m.ActionShot, &acted); err != nil {
			return nil, err
		}
		m.ReceivedAt, m.SeenAt, m.ActedAt = parseTS(rec), parseTS(seen), parseTS(acted)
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

// InboxActedBetween lists the e-mails jobpilot acted on in [from, to),
// oldest first.
func (s *Store) InboxActedBetween(ctx context.Context, from, to time.Time) ([]InboxMessage, error) {
	return s.inboxQuery(ctx, `m.acted_at >= ? AND m.acted_at < ?`, ts(from), ts(to))
}

// InboxToConfirm lists the e-mails received at or after since whose
// confirmation link was not opened yet, oldest first.
func (s *Store) InboxToConfirm(ctx context.Context, since time.Time) ([]InboxMessage, error) {
	return s.inboxQuery(ctx, `m.action = ? AND m.action_result = '' AND m.received_at >= ?`, ActionConfirm, ts(since))
}

// SetInboxActed records what came of the action on an e-mail and, when the
// e-mail is linked to a job, adds an inbox_action event to the job.
func (s *Store) SetInboxActed(ctx context.Context, id int64, result, note, shot string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := ts(s.now())
	res, err := tx.ExecContext(ctx, `UPDATE inbox_messages SET action_result = ?, action_note = ?, action_shot = ?, acted_at = ? WHERE id = ?`,
		result, note, shot, now, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	msg := result
	if note != "" {
		msg += ": " + note
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO events (job_id, kind, message, at)
		SELECT job_id, 'inbox_action', ?, ? FROM inbox_messages WHERE id = ? AND job_id IS NOT NULL`, msg, now, id); err != nil {
		return err
	}
	return tx.Commit()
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
