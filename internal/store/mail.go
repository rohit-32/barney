package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/oc-products/barney/internal/domain"
)

// ---------------------------------------------------------------- mailboxes

// InsertMailbox stores a sending identity. Credentials are written separately
// through PutSecret under CredentialName.
func (s *Store) InsertMailbox(ctx context.Context, m Mailbox) (Mailbox, error) {
	if m.ID == "" {
		m.ID = domain.NewID("mb")
	}
	if m.CredentialName == "" {
		m.CredentialName = "mailbox:" + m.ID
	}
	if m.DailyCap <= 0 {
		m.DailyCap = 50
	}
	if m.SendWindow == "" {
		m.SendWindow = "09:00-17:00"
	}
	if m.Timezone == "" {
		m.Timezone = "UTC"
	}
	if m.Status == "" {
		m.Status = "ok"
	}
	m.Email = domain.NormalizeEmail(m.Email)
	m.CreatedAt = stamp(s.now())
	if m.WarmupStarted == "" {
		m.WarmupStarted = m.CreatedAt
	}
	_, err := s.DB.ExecContext(ctx, `INSERT INTO mailboxes(id, provider, email, display_name, credential_name, daily_cap, warmup_day, warmup_started, send_window, timezone, status, dmarc, created_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		m.ID, m.Provider, m.Email, m.DisplayName, m.CredentialName, m.DailyCap, m.WarmupDay, m.WarmupStarted, m.SendWindow, m.Timezone, m.Status, boolInt(m.DMARC), m.CreatedAt)
	return m, err
}

// ListMailboxes returns the senders in creation order.
func (s *Store) ListMailboxes(ctx context.Context) ([]Mailbox, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT id, provider, email, display_name, credential_name, daily_cap, warmup_day, warmup_started, send_window, timezone, status, dmarc, last_error, created_at
		FROM mailboxes ORDER BY created_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Mailbox
	for rows.Next() {
		m, err := scanMailbox(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// MailboxByID loads one sender.
func (s *Store) MailboxByID(ctx context.Context, id string) (Mailbox, error) {
	row := s.DB.QueryRowContext(ctx, `SELECT id, provider, email, display_name, credential_name, daily_cap, warmup_day, warmup_started, send_window, timezone, status, dmarc, last_error, created_at
		FROM mailboxes WHERE id = ?`, id)
	return scanMailbox(row)
}

func scanMailbox(row rowScanner) (Mailbox, error) {
	var m Mailbox
	var dmarc int
	err := row.Scan(&m.ID, &m.Provider, &m.Email, &m.DisplayName, &m.CredentialName, &m.DailyCap, &m.WarmupDay, &m.WarmupStarted,
		&m.SendWindow, &m.Timezone, &m.Status, &dmarc, &m.LastError, &m.CreatedAt)
	m.DMARC = dmarc == 1
	return m, err
}

// UpdateMailboxCheck records the result of a connection/DMARC test.
func (s *Store) UpdateMailboxCheck(ctx context.Context, id, status string, dmarc bool, lastError string) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE mailboxes SET status = ?, dmarc = ?, last_error = ? WHERE id = ?`,
		status, boolInt(dmarc), strings.TrimSpace(lastError), id)
	return err
}

// PickMailbox chooses a sender for a due row: the row's mailbox when set,
// otherwise the first healthy mailbox.
func (s *Store) PickMailbox(ctx context.Context, preferred string) (Mailbox, error) {
	if preferred != "" {
		if m, err := s.MailboxByID(ctx, preferred); err == nil && m.Status != "bad" {
			return m, nil
		}
	}
	rows, err := s.ListMailboxes(ctx)
	if err != nil {
		return Mailbox{}, err
	}
	for _, m := range rows {
		if m.Status != "bad" {
			return m, nil
		}
	}
	return Mailbox{}, errors.New("no mailbox configured")
}

// ------------------------------------------------------------ conversations

// UpsertConversation creates or updates the thread for a prospect.
func (s *Store) UpsertConversation(ctx context.Context, prospectID, companyID, intent, status string) (string, error) {
	if status == "" {
		status = "open"
	}
	now := stamp(s.now())
	var id string
	err := s.DB.QueryRowContext(ctx, `SELECT id FROM conversations WHERE prospect_id = ?`, prospectID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		id = domain.NewID("v")
		_, err = s.DB.ExecContext(ctx, `INSERT INTO conversations(id, prospect_id, company_id, status, last_intent, snoozed_until, created_at, updated_at)
			VALUES(?,?,?,?,?, '', ?,?)`, id, prospectID, companyID, status, intent, now, now)
		return id, err
	}
	if err != nil {
		return "", err
	}
	_, err = s.DB.ExecContext(ctx, `UPDATE conversations SET status = ?, last_intent = ?, snoozed_until = '', updated_at = ? WHERE id = ?`,
		status, intent, now, id)
	return id, err
}

// Conversations returns every thread, newest first.
func (s *Store) Conversations(ctx context.Context) ([]Conversation, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT id, prospect_id, company_id, status, last_intent, snoozed_until, created_at, updated_at
		FROM conversations ORDER BY updated_at DESC LIMIT 200`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Conversation
	for rows.Next() {
		var c Conversation
		if err := rows.Scan(&c.ID, &c.ProspectID, &c.CompanyID, &c.Status, &c.LastIntent, &c.SnoozedUntil, &c.CreatedAt, &c.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// ConversationByID loads one thread.
func (s *Store) ConversationByID(ctx context.Context, id string) (Conversation, error) {
	var c Conversation
	err := s.DB.QueryRowContext(ctx, `SELECT id, prospect_id, company_id, status, last_intent, snoozed_until, created_at, updated_at
		FROM conversations WHERE id = ?`, id).
		Scan(&c.ID, &c.ProspectID, &c.CompanyID, &c.Status, &c.LastIntent, &c.SnoozedUntil, &c.CreatedAt, &c.UpdatedAt)
	return c, err
}

// SetConversationStatus closes or reopens a thread.
func (s *Store) SetConversationStatus(ctx context.Context, id, status string) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE conversations SET status = ?, updated_at = ? WHERE id = ?`, status, stamp(s.now()), id)
	return err
}

// SnoozeConversation pushes a thread to a date.
func (s *Store) SnoozeConversation(ctx context.Context, id string, until time.Time, status string) error {
	if status == "" {
		status = "snoozed"
	}
	_, err := s.DB.ExecContext(ctx, `UPDATE conversations SET status = ?, snoozed_until = ?, updated_at = ? WHERE id = ?`,
		status, stamp(until), stamp(s.now()), id)
	return err
}

// NeedsYouCount counts threads waiting for a human.
func (s *Store) NeedsYouCount(ctx context.Context) int {
	var n int
	_ = s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM conversations WHERE status = 'needs_you'`).Scan(&n)
	return n
}

// ------------------------------------------------------------------ inbound

// InsertInbound stores a received message, deduped by internet_message_id.
func (s *Store) InsertInbound(ctx context.Context, in Inbound) (bool, error) {
	if in.ID == "" {
		in.ID = domain.NewID("in")
	}
	if in.ReceivedAt == "" {
		in.ReceivedAt = stamp(s.now())
	}
	if strings.TrimSpace(in.InternetMessageID) == "" {
		in.InternetMessageID = in.ID
	}
	res, err := s.DB.ExecContext(ctx, `INSERT INTO inbound_messages(id, prospect_id, company_id, from_addr, subject, body, kind, internet_message_id, received_at)
		VALUES(?,?,?,?,?,?,?,?,?) ON CONFLICT(internet_message_id) DO NOTHING`,
		in.ID, in.ProspectID, in.CompanyID, in.From, in.Subject, in.Body, in.Kind, in.InternetMessageID, in.ReceivedAt)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// InboundForProspect returns the thread's received messages.
func (s *Store) InboundForProspect(ctx context.Context, prospectID string, limit int) ([]Inbound, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT id, prospect_id, company_id, from_addr, subject, body, kind, internet_message_id, received_at
		FROM inbound_messages WHERE prospect_id = ? ORDER BY received_at DESC LIMIT ?`, prospectID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Inbound
	for rows.Next() {
		var m Inbound
		if err := rows.Scan(&m.ID, &m.ProspectID, &m.CompanyID, &m.From, &m.Subject, &m.Body, &m.Kind, &m.InternetMessageID, &m.ReceivedAt); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// SentForProspect returns the outbound messages of a thread.
func (s *Store) SentForProspect(ctx context.Context, prospectID string, limit int) ([]OutboxRow, error) {
	rows, err := s.DB.QueryContext(ctx, outboxSelect+` WHERE o.prospect_id = ? AND o.status = 'sent' ORDER BY o.sent_at LIMIT ?`, prospectID, limit)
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

// LatestReplyDraft returns the pending reply draft for a prospect.
func (s *Store) LatestReplyDraft(ctx context.Context, prospectID string) (OutboxRow, error) {
	row := s.DB.QueryRowContext(ctx, outboxSelect+` WHERE o.prospect_id = ? AND o.kind = 'reply' AND o.status IN ('draft','hold')
		ORDER BY o.created_at DESC LIMIT 1`, prospectID)
	return scanOutboxRow(row)
}

// LastSentForProspect returns the most recent sent row (for threading).
func (s *Store) LastSentForProspect(ctx context.Context, prospectID string) (OutboxRow, error) {
	row := s.DB.QueryRowContext(ctx, outboxSelect+` WHERE o.prospect_id = ? AND o.status = 'sent' ORDER BY o.sent_at DESC LIMIT 1`, prospectID)
	return scanOutboxRow(row)
}

// -------------------------------------------------------------- suppressions

// AddSuppression records an email or domain that must never receive mail.
func (s *Store) AddSuppression(ctx context.Context, value, kind, reason, source string) error {
	value = strings.ToLower(strings.TrimSpace(value))
	if value == "" {
		return errors.New("suppression: empty value")
	}
	if kind == "" {
		if strings.Contains(value, "@") {
			kind = "email"
		} else {
			kind = "domain"
		}
	}
	if source == "" {
		source = "manual"
	}
	_, err := s.DB.ExecContext(ctx, `INSERT INTO suppressions(id, value, kind, reason, source, created_at) VALUES(?,?,?,?,?,?)
		ON CONFLICT(value, kind) DO UPDATE SET reason = excluded.reason`,
		domain.NewID("s"), value, kind, reason, source, stamp(s.now()))
	return err
}

// IsSuppressed checks both the address and its domain.
func (s *Store) IsSuppressed(ctx context.Context, email string) bool {
	email = domain.NormalizeEmail(email)
	if email == "" {
		return false
	}
	d := domain.DomainOf(email)
	var n int
	_ = s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM suppressions WHERE value = ? OR (kind = 'domain' AND value = ?)`, email, d).Scan(&n)
	return n > 0
}

// ListSuppressions returns the do-not-contact list.
func (s *Store) ListSuppressions(ctx context.Context) ([]Suppression, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT id, value, kind, reason, source, created_at FROM suppressions ORDER BY created_at DESC LIMIT 200`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Suppression
	for rows.Next() {
		var x Suppression
		if err := rows.Scan(&x.ID, &x.Value, &x.Kind, &x.Reason, &x.Source, &x.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

// BounceCounts returns bounced and sent counts per company.
func (s *Store) BounceCounts(ctx context.Context, companyID string) (sent, bounced int) {
	_ = s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM outbox o JOIN prospects p ON p.id = o.prospect_id WHERE p.company_id = ? AND o.status = 'sent'`, companyID).Scan(&sent)
	_ = s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM inbound_messages WHERE company_id = ? AND kind = 'bounce'`, companyID).Scan(&bounced)
	return
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
