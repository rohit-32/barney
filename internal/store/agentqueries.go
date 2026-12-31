package store

import "context"

// ProspectsToWrite returns contactable people with no sequence yet.
func (s *Store) ProspectsToWrite(ctx context.Context, limit int, catchAll bool) ([]Prospect, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT p.id, p.company_id, p.name, p.title, p.email, p.email_status, p.score, p.status,
		p.linkedin_url, p.created_at, COALESCE(c.name,''), COALESCE(c.domain,'')
		FROM prospects p JOIN companies c ON c.id = p.company_id
		WHERE (p.email_status = 'verified' OR (p.email_status = 'risky' AND ?)) AND p.status NOT IN ('invalid','no_signal','wrong_title','queued','replied','closed')
		AND NOT EXISTS (SELECT 1 FROM outbox o WHERE o.prospect_id = p.id)
		ORDER BY p.score DESC, p.created_at LIMIT ?`, boolInt(catchAll), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Prospect
	for rows.Next() {
		var p Prospect
		if err := rows.Scan(&p.ID, &p.CompanyID, &p.Name, &p.Title, &p.Email, &p.EmailStatus, &p.Score, &p.Status,
			&p.LinkedIn, &p.CreatedAt, &p.Company, &p.Domain); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// CountProspectsToWrite is the queue depth for the writer.
func (s *Store) CountProspectsToWrite(ctx context.Context, catchAll bool) int {
	var n int
	_ = s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM prospects p JOIN companies c ON c.id = p.company_id
		WHERE (p.email_status = 'verified' OR (p.email_status = 'risky' AND ?)) AND p.status NOT IN ('invalid','no_signal','wrong_title','queued','replied','closed')
		AND NOT EXISTS (SELECT 1 FROM outbox o WHERE o.prospect_id = p.id)`, boolInt(catchAll)).Scan(&n)
	return n
}

// MarkProspectStatus advances the prospect lifecycle.
func (s *Store) MarkProspectStatus(ctx context.Context, id, status string) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE prospects SET status = ? WHERE id = ?`, status, id)
	return err
}

// SetCompanyStatus advances the company lifecycle with an optional reason.
func (s *Store) SetCompanyStatus(ctx context.Context, id, status, reason string) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE companies SET status = ?, reason = ?, updated_at = ? WHERE id = ?`,
		status, reason, stamp(s.now()), id)
	return err
}

// CompanyCount returns the total (including excluded).
func (s *Store) CompanyCount(ctx context.Context) int {
	var n int
	_ = s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM companies`).Scan(&n)
	return n
}

// LastSentThread returns the thread id of the last send to a prospect.
func (s *Store) LastSentThread(ctx context.Context, prospectID string) string {
	var thread string
	_ = s.DB.QueryRowContext(ctx, `SELECT thread_id FROM outbox WHERE prospect_id = ? AND status = 'sent' ORDER BY sent_at DESC LIMIT 1`, prospectID).Scan(&thread)
	return thread
}

// LastSentMailbox returns the mailbox that last wrote to a prospect.
func (s *Store) LastSentMailbox(ctx context.Context, prospectID string) string {
	var mb string
	_ = s.DB.QueryRowContext(ctx, `SELECT mailbox_id FROM outbox WHERE prospect_id = ? AND status = 'sent' AND mailbox_id != '' ORDER BY sent_at DESC LIMIT 1`, prospectID).Scan(&mb)
	return mb
}

// HasReplyDraft reports whether a reply is already waiting for approval.
func (s *Store) HasReplyDraft(ctx context.Context, prospectID string) bool {
	var n int
	_ = s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM outbox WHERE prospect_id = ? AND kind = 'reply' AND status IN ('draft','approved','sending')`, prospectID).Scan(&n)
	return n > 0
}

// SetLastPoll records when a mailbox was last polled.
func (s *Store) SetLastPoll(ctx context.Context, mailboxID, stampValue string) {
	_ = s.SetSetting(ctx, "last_poll:"+mailboxID, stampValue)
}

// LastPoll returns the stored poll time or "".
func (s *Store) LastPoll(ctx context.Context, mailboxID string) string {
	var v string
	_ = s.GetSetting(ctx, "last_poll:"+mailboxID, &v)
	return v
}

// NextStep is the next free outbox step for a prospect, used by reply drafts
// so they do not collide with the cold sequence's slots.
func (s *Store) NextStep(ctx context.Context, prospectID string) int {
	var n int
	_ = s.DB.QueryRowContext(ctx, `SELECT COALESCE(MAX(step),0) FROM outbox WHERE prospect_id = ?`, prospectID).Scan(&n)
	return n + 1
}
