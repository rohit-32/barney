package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/oc-products/barney/internal/domain"
	"github.com/oc-products/barney/internal/logs"
)

// AddEvent appends to the audit trail and mirrors it into the shared admin log.
func (s *Store) AddEvent(ctx context.Context, kind, text string, needsYou bool) {
	_, _ = s.DB.ExecContext(ctx, `INSERT INTO events(kind, text, needs_you, created_at) VALUES(?,?,?,?)`,
		kind, text, boolInt(needsYou), stamp(s.now()))
	if s.Logs == nil {
		return
	}
	projectID := s.projectID
	if projectID == "" && s.Registry != nil {
		_ = s.Registry.QueryRowContext(ctx, `SELECT id FROM projects ORDER BY active DESC, created_at LIMIT 1`).Scan(&projectID)
	}
	_ = s.Logs.Add(ctx, logs.Row{
		Level: "info", Source: "audit", Event: kind, Message: text,
		ProjectID: projectID, NeedsYou: needsYou,
	})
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
//
// Lifecycle: pending --ClaimJob--> running --FinishJob(nil)--> done
//                                      \--FinishJob(err)--> pending (backoff)
//                                                           \-> dead (attempts exhausted)
// A running job whose lease expires (crash) is reclaimable by the next
// ClaimJob; a job that keeps losing its lease is dead-lettered instead of
// looping forever.

const (
	// MaxJobAttempts bounds claim cycles per job.
	MaxJobAttempts = 3
	// JobLease is how long a claim lasts before it may be reclaimed.
	JobLease = 15 * time.Minute
)

// ErrJobExists is returned when an active job for the same kind and subject
// already exists.
var ErrJobExists = errors.New("job already queued")

// ErrJobNotFound is returned when finishing a job that does not exist.
var ErrJobNotFound = errors.New("job not found")

// ErrJobNotRunning is returned when finishing a job that is not currently
// claimed (pending, done or dead).
var ErrJobNotRunning = errors.New("job not running")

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

// ClaimJob atomically leases the oldest due job of the given kind. Due means
// pending with run_at reached, or running with an expired lease (the previous
// owner crashed — reclaiming it counts as a new attempt). Expired jobs that
// have already used every attempt are dead-lettered and skipped.
func (s *Store) ClaimJob(ctx context.Context, kind string) (Job, bool, error) {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return Job{}, false, err
	}
	defer tx.Rollback()
	now := s.now()
	nowStamp := stamp(now)
	deadLettered := false
	deadID := ""
	deadAttempts := 0
	for {
		var j Job
		err := tx.QueryRowContext(ctx, `SELECT id, kind, subject_id, status, run_at, attempts, lease_until, last_error, created_at
			FROM jobs WHERE kind = ? AND ((status = 'pending' AND run_at <= ?) OR (status = 'running' AND lease_until != '' AND lease_until < ?))
			ORDER BY run_at, created_at LIMIT 1`, kind, nowStamp, nowStamp).
			Scan(&j.ID, &j.Kind, &j.SubjectID, &j.Status, &j.RunAt, &j.Attempts, &j.LeaseUntil, &j.LastError, &j.CreatedAt)
		if errors.Is(err, sql.ErrNoRows) {
			// Commit any dead-letters written above before reporting empty.
			if deadLettered {
				if err := tx.Commit(); err != nil {
					return Job{}, false, err
				}
				s.warnJob("job dead-lettered", "job.dead", deadID, "", deadAttempts, nil)
			}
			return Job{}, false, nil
		}
		if err != nil {
			return Job{}, false, err
		}
		if j.Status == "running" && j.Attempts >= MaxJobAttempts {
			// Crash loop: dead-letter it and look for the next job.
			if _, err := tx.ExecContext(ctx, `UPDATE jobs SET status = 'dead', lease_until = '', last_error = ? WHERE id = ? AND status = 'running'`,
				fmt.Sprintf("lease expired after %d attempts", j.Attempts), j.ID); err != nil {
				return Job{}, false, err
			}
			deadLettered = true
			deadID = j.ID
			deadAttempts = j.Attempts
			continue
		}
		lease := stamp(now.Add(JobLease))
		res, err := tx.ExecContext(ctx, `UPDATE jobs SET status = 'running', attempts = attempts + 1, lease_until = ? WHERE id = ? AND status = ?`, lease, j.ID, j.Status)
		if err != nil {
			return Job{}, false, err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			continue // raced with another claim; re-read the queue
		}
		if err := tx.Commit(); err != nil {
			return Job{}, false, err
		}
		if deadLettered {
			s.warnJob("job dead-lettered", "job.dead", deadID, "", deadAttempts, nil)
		}
		j.Status = "running"
		j.Attempts++
		j.LeaseUntil = lease
		return j, true, nil
	}
}

// FinishJob completes a claimed job. Success marks it done. Failure returns
// it to pending with a quadratic backoff (1m, 4m, …) while attempts remain,
// then dead-letters it. Only a running job can be finished: finishing a
// pending/done/dead job is an error rather than a silent status rewrite.
func (s *Store) FinishJob(ctx context.Context, id string, jobErr error) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var attempts int
	var status, kind string
	err = tx.QueryRowContext(ctx, `SELECT attempts, status, kind FROM jobs WHERE id = ?`, id).Scan(&attempts, &status, &kind)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrJobNotFound
	}
	if err != nil {
		return err
	}
	if status != "running" {
		return fmt.Errorf("%w: job %s is %s", ErrJobNotRunning, id, status)
	}
	var res sql.Result
	switch {
	case jobErr == nil:
		res, err = tx.ExecContext(ctx, `UPDATE jobs SET status = 'done', lease_until = '', last_error = '' WHERE id = ? AND status = 'running'`, id)
	case attempts >= MaxJobAttempts:
		res, err = tx.ExecContext(ctx, `UPDATE jobs SET status = 'dead', lease_until = '', last_error = ? WHERE id = ? AND status = 'running'`,
			truncateJobError(jobErr.Error()), id)
	default:
		n := attempts
		if n < 1 {
			n = 1
		}
		backoff := time.Duration(n*n) * time.Minute
		res, err = tx.ExecContext(ctx, `UPDATE jobs SET status = 'pending', run_at = ?, lease_until = '', last_error = ? WHERE id = ? AND status = 'running'`,
			stamp(s.now().Add(backoff)), truncateJobError(jobErr.Error()), id)
	}
	if err != nil {
		return err
	}
	if rows, _ := res.RowsAffected(); rows != 1 {
		return fmt.Errorf("%w: job %s changed underfoot", ErrJobNotRunning, id)
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if jobErr != nil {
		event := "job.retry"
		if attempts >= MaxJobAttempts {
			event = "job.dead"
		}
		s.warnJob("job failed", event, id, kind, attempts, jobErr)
	}
	return nil
}

func (s *Store) warnJob(msg, event, jobID, kind string, attempts int, jobErr error) {
	if s.log == nil {
		return
	}
	args := []any{"source", "worker", "event", event, "job", jobID, "kind", kind, "attempts", attempts}
	if s.projectID != "" {
		args = append(args, "project_id", s.projectID)
	}
	if jobErr != nil {
		args = append(args, "error", truncateJobError(jobErr.Error()))
	}
	s.log.Warn(msg, args...)
}

func truncateJobError(msg string) string {
	const max = 500
	r := []rune(msg)
	if len(r) <= max {
		return msg
	}
	return string(r[:max]) + "…"
}

// HasActiveJob reports whether kind/subject is pending or running, whatever
// its scheduled time. Use it to know a job exists, not that it is due.
func (s *Store) HasActiveJob(ctx context.Context, kind, subjectID string) bool {
	var n int
	_ = s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM jobs WHERE kind = ? AND subject_id = ? AND status IN ('pending','running')`, kind, subjectID).Scan(&n)
	return n > 0
}

// HasDueJob reports whether kind/subject can be claimed right now: pending
// and run_at reached, or running with an expired lease. A job waiting out a
// retry backoff (or scheduled for the future) is active but not due.
func (s *Store) HasDueJob(ctx context.Context, kind, subjectID string) bool {
	now := stamp(s.now())
	var n int
	_ = s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM jobs WHERE kind = ? AND subject_id = ? AND ((status = 'pending' AND run_at <= ?) OR (status = 'running' AND lease_until != '' AND lease_until < ?))`,
		kind, subjectID, now, now).Scan(&n)
	return n > 0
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
	// Only the jobs_active unique index should surface as ErrJobExists;
	// other constraint failures (FK, CHECK, PK) are real errors.
	return strings.Contains(err.Error(), "UNIQUE constraint failed")
}

// DailySendCounts returns today's sends per mailbox for the sidebar.
func (s *Store) DailySendCounts(ctx context.Context) (total, cap int) {
	start := time.Date(s.now().Year(), s.now().Month(), s.now().Day(), 0, 0, 0, 0, time.UTC)
	var t int
	_ = s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM outbox WHERE status = 'sent' AND sent_at >= ?`, stamp(start)).Scan(&t)
	_ = s.DB.QueryRowContext(ctx, `SELECT COALESCE(SUM(daily_cap),0) FROM mailboxes`).Scan(&cap)
	return t, cap
}
