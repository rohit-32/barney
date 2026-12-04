package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/oc-products/barney/internal/domain"
)

// InsertDraft adds one outbox row. Duplicates on (prospect_id, step) are
// ignored, which is what keeps re-runs idempotent.
func (s *Store) InsertDraft(ctx context.Context, d Draft) (string, bool, error) {
	if d.Status == "" {
		d.Status = "draft"
	}
	if d.Kind == "" {
		d.Kind = "cold"
	}
	if d.Step < 1 {
		d.Step = 1
	}
	id := domain.NewID("o")
	res, err := s.DB.ExecContext(ctx, `INSERT INTO outbox(id, prospect_id, mailbox_id, campaign_id, step, subject, body, status, send_at, kind, thread_id, in_reply_to, signal_code, score, created_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?) ON CONFLICT(prospect_id, step) DO NOTHING`,
		id, d.ProspectID, d.MailboxID, d.CampaignID, d.Step, d.Subject, d.Body, d.Status, d.SendAt, d.Kind, d.ThreadID, d.InReplyTo, d.SignalCode, d.Score, stamp(s.now()))
	if err != nil {
		return "", false, err
	}
	n, _ := res.RowsAffected()
	return id, n > 0, nil
}

// OutboxRow loads one row with its joins.
func (s *Store) OutboxRow(ctx context.Context, id string) (OutboxRow, error) {
	row := s.DB.QueryRowContext(ctx, outboxSelect+` WHERE o.id = ?`, id)
	return scanOutboxRow(row)
}

const outboxSelect = `SELECT o.id, o.prospect_id, COALESCE(p.name,''), p.company_id, COALESCE(c.name,''), COALESCE(p.email,''), COALESCE(p.email_status,''),
	o.mailbox_id, o.campaign_id, COALESCE(t.name,''), o.step, o.subject, o.body, o.status, o.send_at,
	o.kind, o.thread_id, o.in_reply_to, o.signal_code, o.score, o.error, o.created_at, o.sent_at
	FROM outbox o
	LEFT JOIN prospects p ON p.id = o.prospect_id
	LEFT JOIN companies c ON c.id = p.company_id
	LEFT JOIN campaigns ca ON ca.id = o.campaign_id
	LEFT JOIN templates t ON t.id = ca.template_id`

type rowScanner interface {
	Scan(dest ...any) error
}

func scanOutboxRow(row rowScanner) (OutboxRow, error) {
	var o OutboxRow
	err := row.Scan(&o.ID, &o.ProspectID, &o.ProspectName, &o.CompanyID, &o.Company, &o.Email, &o.EmailStatus,
		&o.MailboxID, &o.CampaignID, &o.TemplateName, &o.Step, &o.Subject, &o.Body, &o.Status, &o.SendAt,
		&o.Kind, &o.ThreadID, &o.InReplyTo, &o.SignalCode, &o.Score, &o.Error, &o.CreatedAt, &o.SentAt)
	return o, err
}

// OutboxForUI returns everything still in play: drafts, approved, held and
// failed rows. Sent history lives on Today and the inbox.
func (s *Store) OutboxForUI(ctx context.Context) ([]OutboxRow, error) {
	rows, err := s.DB.QueryContext(ctx, outboxSelect+` WHERE o.status NOT IN ('sent','cancelled') ORDER BY o.score DESC, o.created_at DESC LIMIT 200`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []OutboxRow
	for rows.Next() {
		o, err := scanOutboxRow(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

// DraftCount counts rows awaiting a human decision.
func (s *Store) DraftCount(ctx context.Context) int {
	var n int
	_ = s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM outbox WHERE status IN ('draft','hold')`).Scan(&n)
	return n
}

// DueApproved returns approved rows whose send time has arrived, best first.
func (s *Store) DueApproved(ctx context.Context, limit int) ([]OutboxRow, error) {
	rows, err := s.DB.QueryContext(ctx, outboxSelect+` WHERE o.status = 'approved' AND (o.send_at = '' OR o.send_at <= ?)
		ORDER BY o.score DESC, o.created_at LIMIT ?`, stamp(s.now()), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []OutboxRow
	for rows.Next() {
		o, err := scanOutboxRow(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

// ApproveOutbox flips one draft to approved. It is the approval gate: nothing
// else sets status to approved.
func (s *Store) ApproveOutbox(ctx context.Context, id string) error {
	res, err := s.DB.ExecContext(ctx, `UPDATE outbox SET status = 'approved', send_at = ?, error = '' WHERE id = ? AND status IN ('draft','hold','failed')`,
		stamp(s.now()), id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return errors.New("approve: draft not found or not approvable")
	}
	return nil
}

// BulkApprove approves every draft, optionally limited to one campaign.
func (s *Store) BulkApprove(ctx context.Context, campaignID string) (int, error) {
	var res sql.Result
	var err error
	if campaignID != "" {
		res, err = s.DB.ExecContext(ctx, `UPDATE outbox SET status = 'approved', send_at = ?, error = '' WHERE status IN ('draft','hold','failed') AND campaign_id = ?`,
			stamp(s.now()), campaignID)
	} else {
		res, err = s.DB.ExecContext(ctx, `UPDATE outbox SET status = 'approved', send_at = ?, error = '' WHERE status IN ('draft','hold','failed')`,
			stamp(s.now()))
	}
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return int(n), nil
}

// RejectOutbox cancels a draft without sending it.
func (s *Store) RejectOutbox(ctx context.Context, id string) error {
	res, err := s.DB.ExecContext(ctx, `UPDATE outbox SET status = 'cancelled' WHERE id = ? AND status IN ('draft','hold','approved','failed')`, id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return errors.New("reject: draft not found")
	}
	return nil
}

// BulkReject cancels the given ids and returns how many flipped.
func (s *Store) BulkReject(ctx context.Context, ids []string) (int, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	ph := strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	res, err := s.DB.ExecContext(ctx, `UPDATE outbox SET status = 'cancelled' WHERE id IN (`+ph+`) AND status IN ('draft','hold','approved','failed')`, args...)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return int(n), nil
}

// EditDraft updates the human-editable fields while a draft is pending.
func (s *Store) EditDraft(ctx context.Context, id, subject, body string) error {
	res, err := s.DB.ExecContext(ctx, `UPDATE outbox SET subject = ?, body = ? WHERE id = ? AND status IN ('draft','hold','approved','failed')`,
		subject, body, id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return errors.New("edit: draft not found or already sent")
	}
	return nil
}

// ClaimSend atomically moves an approved row to sending so two heartbeats
// cannot send it twice.
func (s *Store) ClaimSend(ctx context.Context, id string) (bool, error) {
	res, err := s.DB.ExecContext(ctx, `UPDATE outbox SET status = 'sending' WHERE id = ? AND status = 'approved'`, id)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// MarkSent records a successful send.
func (s *Store) MarkSent(ctx context.Context, id, mailboxID, threadID string) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE outbox SET status = 'sent', mailbox_id = ?, thread_id = ?, sent_at = ?, error = '' WHERE id = ?`,
		mailboxID, threadID, stamp(s.now()), id)
	return err
}

// MarkSendFailed records the failure reason; the row can be retried by hand.
func (s *Store) MarkSendFailed(ctx context.Context, id, reason string) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE outbox SET status = 'failed', error = ? WHERE id = ?`, reason, id)
	return err
}

// CancelPendingSteps cancels every unsent cold step for a company. Reply
// drafts are kept so a human can still answer.
func (s *Store) CancelPendingSteps(ctx context.Context, companyID string) (int, error) {
	res, err := s.DB.ExecContext(ctx, `UPDATE outbox SET status = 'cancelled'
		WHERE kind = 'cold' AND status IN ('draft','hold','approved','failed')
		AND prospect_id IN (SELECT id FROM prospects WHERE company_id = ?)`, companyID)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return int(n), nil
}

// StepsForProspect returns the rows of one sequence.
func (s *Store) StepsForProspect(ctx context.Context, prospectID string) ([]OutboxRow, error) {
	rows, err := s.DB.QueryContext(ctx, outboxSelect+` WHERE o.prospect_id = ? ORDER BY o.step`, prospectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []OutboxRow
	for rows.Next() {
		o, err := scanOutboxRow(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

// SentToday counts cold sends from a mailbox on a UTC day.
func (s *Store) SentToday(ctx context.Context, mailboxID string) int {
	start := time.Date(s.now().Year(), s.now().Month(), s.now().Day(), 0, 0, 0, 0, time.UTC)
	var n int
	_ = s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM outbox WHERE mailbox_id = ? AND status = 'sent' AND sent_at >= ?`,
		mailboxID, stamp(start)).Scan(&n)
	return n
}

// SentTodayDomain counts today's cold sends to one company domain.
func (s *Store) SentTodayDomain(ctx context.Context, companyID string) int {
	start := time.Date(s.now().Year(), s.now().Month(), s.now().Day(), 0, 0, 0, 0, time.UTC)
	var n int
	_ = s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM outbox o JOIN prospects p ON p.id = o.prospect_id
		WHERE p.company_id = ? AND o.status = 'sent' AND o.sent_at >= ?`, companyID, stamp(start)).Scan(&n)
	return n
}

// SentStats returns sent, replies and bounce counts.
func (s *Store) SentStats(ctx context.Context) (sent, replies, bounces int) {
	_ = s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM outbox WHERE status = 'sent'`).Scan(&sent)
	_ = s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM inbound_messages WHERE kind = 'reply'`).Scan(&replies)
	_ = s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM inbound_messages WHERE kind = 'bounce'`).Scan(&bounces)
	return
}

// PendingSequenceForProspect reports whether the prospect still has unsent
// cold steps, which is what the writer uses to avoid duplicate sequences.
func (s *Store) PendingSequenceForProspect(ctx context.Context, prospectID string) bool {
	var n int
	_ = s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM outbox WHERE prospect_id = ? AND kind = 'cold'`, prospectID).Scan(&n)
	return n > 0
}
