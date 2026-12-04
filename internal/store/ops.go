package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/oc-products/barney/internal/domain"
)

// AddEvent appends to the audit trail.
func (s *Store) AddEvent(ctx context.Context, kind, text string, needsYou bool) {
	_, _ = s.DB.ExecContext(ctx, `INSERT INTO events(kind, text, needs_you, created_at) VALUES(?,?,?,?)`,
		kind, text, boolInt(needsYou), stamp(s.now()))
}

// RecentEvents returns the newest events first.
func (s *Store) RecentEvents(ctx context.Context, limit int) ([]Event, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT kind, text, needs_you, created_at FROM events ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Event
	for rows.Next() {
		var e Event
		var needs int
		if err := rows.Scan(&e.Kind, &e.Text, &needs, &e.At); err != nil {
			return nil, err
		}
		e.NeedsYou = needs == 1
		out = append(out, e)
	}
	return out, rows.Err()
}

// ---------------------------------------------------------------- job queue

// ErrJobExists is returned when an active job for the same kind and subject
// already exists.
var ErrJobExists = errors.New("job already queued")

// EnqueueJob inserts a pending job unless an active one exists.
func (s *Store) EnqueueJob(ctx context.Context, kind, subjectID string, runAt time.Time) (Job, error) {
	if runAt.IsZero() {
		runAt = s.now()
	}
	j := Job{ID: domain.NewID("j"), Kind: kind, SubjectID: subjectID, Status: "pending", RunAt: stamp(runAt), CreatedAt: stamp(s.now())}
	_, err := s.DB.ExecContext(ctx, `INSERT INTO jobs(id, kind, subject_id, status, run_at, attempts, lease_until, last_error, created_at)
		VALUES(?,?,?, 'pending', ?,0, '', '', ?)`, j.ID, j.Kind, j.SubjectID, j.RunAt, j.CreatedAt)
	if err != nil {
		if isUniqueViolation(err) {
			return Job{}, ErrJobExists
		}
		return Job{}, err
	}
	return j, nil
}

// ClaimJob atomically leases the oldest due job.
func (s *Store) ClaimJob(ctx context.Context) (Job, bool, error) {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return Job{}, false, err
	}
	defer tx.Rollback()
	var j Job
	err = tx.QueryRowContext(ctx, `SELECT id, kind, subject_id, status, run_at, attempts, lease_until, last_error, created_at
		FROM jobs WHERE status = 'pending' AND run_at <= ? ORDER BY run_at, created_at LIMIT 1`, stamp(s.now())).
		Scan(&j.ID, &j.Kind, &j.SubjectID, &j.Status, &j.RunAt, &j.Attempts, &j.LeaseUntil, &j.LastError, &j.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return Job{}, false, nil
	}
	if err != nil {
		return Job{}, false, err
	}
	lease := stamp(s.now().Add(15 * time.Minute))
	res, err := tx.ExecContext(ctx, `UPDATE jobs SET status = 'running', attempts = attempts + 1, lease_until = ? WHERE id = ? AND status = 'pending'`, lease, j.ID)
	if err != nil {
		return Job{}, false, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return Job{}, false, nil
	}
	if err := tx.Commit(); err != nil {
		return Job{}, false, err
	}
	j.Status = "running"
	j.Attempts++
	j.LeaseUntil = lease
	return j, true, nil
}

// FinishJob marks a job done or failed. Failed jobs return to pending with a
// backoff when attempts remain.
func (s *Store) FinishJob(ctx context.Context, id string, jobErr error) error {
	var attempts int
	var status string
	if err := s.DB.QueryRowContext(ctx, `SELECT attempts, status FROM jobs WHERE id = ?`, id).Scan(&attempts, &status); err != nil {
		return err
	}
	if jobErr == nil {
		_, err := s.DB.ExecContext(ctx, `UPDATE jobs SET status = 'done', lease_until = '', last_error = '' WHERE id = ?`, id)
		return err
	}
	msg := jobErr.Error()
	if attempts >= 3 {
		_, err := s.DB.ExecContext(ctx, `UPDATE jobs SET status = 'dead', lease_until = '', last_error = ? WHERE id = ?`, msg, id)
		return err
	}
	backoff := time.Duration(attempts*attempts) * time.Minute
	_, err := s.DB.ExecContext(ctx, `UPDATE jobs SET status = 'pending', run_at = ?, lease_until = '', last_error = ? WHERE id = ?`,
		stamp(s.now().Add(backoff)), msg, id)
	return err
}

// HasActiveJob reports whether kind/subject is pending or running.
func (s *Store) HasActiveJob(ctx context.Context, kind, subjectID string) bool {
	var n int
	_ = s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM jobs WHERE kind = ? AND subject_id = ? AND status IN ('pending','running')`, kind, subjectID).Scan(&n)
	return n > 0
}

// RequeueStaleJobs releases leases older than the heartbeat.
func (s *Store) RequeueStaleJobs(ctx context.Context) {
	_, _ = s.DB.ExecContext(ctx, `UPDATE jobs SET status = 'pending', lease_until = '' WHERE status = 'running' AND lease_until != '' AND lease_until < ?`, stamp(s.now()))
}

// RetireJobs completes every pending job of a kind (manual run drained it).
func (s *Store) RetireJobs(ctx context.Context, kind string) {
	_, _ = s.DB.ExecContext(ctx, `UPDATE jobs SET status = 'done', lease_until = '' WHERE kind = ? AND status IN ('pending','running')`, kind)
}

// PendingJobs counts queued work, shown in Settings.
func (s *Store) PendingJobs(ctx context.Context) int {
	var n int
	_ = s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM jobs WHERE status IN ('pending','running')`).Scan(&n)
	return n
}

func isUniqueViolation(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	return strings.Contains(msg, "UNIQUE constraint failed") || strings.Contains(msg, "constraint failed")
}

// DailySendCounts returns today's sends per mailbox for the sidebar.
func (s *Store) DailySendCounts(ctx context.Context) (total, cap int) {
	start := time.Date(s.now().Year(), s.now().Month(), s.now().Day(), 0, 0, 0, 0, time.UTC)
	var t int
	_ = s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM outbox WHERE status = 'sent' AND sent_at >= ?`, stamp(start)).Scan(&t)
	_ = s.DB.QueryRowContext(ctx, `SELECT COALESCE(SUM(daily_cap),0) FROM mailboxes`).Scan(&cap)
	return t, cap
}
