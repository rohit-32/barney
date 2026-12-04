package store

import (
	"context"
	"database/sql"
	"errors"

	"github.com/oc-products/barney/internal/domain"
)

// ChatMessage is one persisted turn of the assistant thread.
type ChatMessage struct {
	ID        string     `json:"id"`
	ProjectID string     `json:"project_id"`
	Role      string     `json:"role"`
	Content   string     `json:"content"`
	ToolCalls []ToolCall `json:"tool_calls"`
	ToolName  string     `json:"tool_name"`
	CreatedAt string     `json:"created_at"`
}

// ToolCall is a serialised call: name plus its input and result summary.
type ToolCall struct {
	Name    string `json:"name"`
	Input   string `json:"input"`
	Summary string `json:"summary"`
}

// Undo is one reversible assistant write.
type Undo struct {
	ID         string `json:"id"`
	MessageID  string `json:"message_id"`
	Target     string `json:"target"`
	Key        string `json:"key"`
	BeforeJSON string `json:"before_json"`
	CreatedAt  string `json:"created_at"`
}

// ActiveProjectID returns the id the chat thread is keyed by.
func (s *Store) ActiveProjectID(ctx context.Context) string {
	p, err := s.ActiveProject(ctx)
	if err != nil {
		return ""
	}
	return p.ID
}

// AppendChat stores one message and returns it.
func (s *Store) AppendChat(ctx context.Context, msg ChatMessage) (ChatMessage, error) {
	if msg.ID == "" {
		msg.ID = domain.NewID("m")
	}
	if msg.ProjectID == "" {
		msg.ProjectID = s.ActiveProjectID(ctx)
	}
	if msg.CreatedAt == "" {
		msg.CreatedAt = stamp(s.now())
	}
	raw, err := marshalJSON(msg.ToolCalls)
	if err != nil {
		return msg, err
	}
	_, err = s.DB.ExecContext(ctx, `INSERT INTO chat_messages(id, project_id, role, content, tool_calls, tool_name, created_at)
		VALUES(?,?,?,?,?,?,?)`, msg.ID, msg.ProjectID, msg.Role, msg.Content, raw, msg.ToolName, msg.CreatedAt)
	return msg, err
}

// ChatThread returns the conversation oldest first.
func (s *Store) ChatThread(ctx context.Context, limit int) ([]ChatMessage, error) {
	if limit <= 0 {
		limit = 60
	}
	pid := s.ActiveProjectID(ctx)
	rows, err := s.DB.QueryContext(ctx, `SELECT id, project_id, role, content, tool_calls, tool_name, created_at
		FROM chat_messages WHERE project_id = ? ORDER BY created_at DESC, rowid DESC LIMIT ?`, pid, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ChatMessage
	for rows.Next() {
		var m ChatMessage
		var calls string
		if err := rows.Scan(&m.ID, &m.ProjectID, &m.Role, &m.Content, &calls, &m.ToolName, &m.CreatedAt); err != nil {
			return nil, err
		}
		_ = unmarshalJSON(calls, &m.ToolCalls)
		if m.ToolCalls == nil {
			m.ToolCalls = []ToolCall{}
		}
		out = append(out, m)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out, nil
}

// ClearChat deletes the active thread and its undo log.
func (s *Store) ClearChat(ctx context.Context) error {
	pid := s.ActiveProjectID(ctx)
	if _, err := s.DB.ExecContext(ctx, `DELETE FROM chat_undo WHERE message_id IN (SELECT id FROM chat_messages WHERE project_id = ?)`, pid); err != nil {
		return err
	}
	_, err := s.DB.ExecContext(ctx, `DELETE FROM chat_messages WHERE project_id = ?`, pid)
	return err
}

// RecordUndo stores the previous value so a write can be reverted.
func (s *Store) RecordUndo(ctx context.Context, messageID, target, key string, before any) (string, error) {
	raw, err := marshalJSON(before)
	if err != nil {
		return "", err
	}
	id := domain.NewID("u")
	_, err = s.DB.ExecContext(ctx, `INSERT INTO chat_undo(id, message_id, target, key, before_json, created_at)
		VALUES(?,?,?,?,?,?)`, id, messageID, target, key, raw, stamp(s.now()))
	return id, err
}

// UndoByID loads one snapshot.
func (s *Store) UndoByID(ctx context.Context, id string) (Undo, error) {
	var u Undo
	err := s.DB.QueryRowContext(ctx, `SELECT id, message_id, target, key, before_json, created_at FROM chat_undo WHERE id = ?`, id).
		Scan(&u.ID, &u.MessageID, &u.Target, &u.Key, &u.BeforeJSON, &u.CreatedAt)
	return u, err
}

// RecentUndo returns the undo entries created by one message.
func (s *Store) RecentUndo(ctx context.Context, messageID string) ([]Undo, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT id, message_id, target, key, before_json, created_at FROM chat_undo WHERE message_id = ? ORDER BY created_at`, messageID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Undo
	for rows.Next() {
		var u Undo
		if err := rows.Scan(&u.ID, &u.MessageID, &u.Target, &u.Key, &u.BeforeJSON, &u.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// DeleteUndo removes a consumed snapshot.
func (s *Store) DeleteUndo(ctx context.Context, id string) error {
	_, err := s.DB.ExecContext(ctx, `DELETE FROM chat_undo WHERE id = ?`, id)
	return err
}

// SettingsRaw reads a setting blob as stored, for undo snapshots.
func (s *Store) SettingsRaw(ctx context.Context, key string) (string, error) {
	var raw string
	err := s.DB.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, key).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return raw, err
}

// SetSettingsRaw writes a blob verbatim (undo restore path).
func (s *Store) SetSettingsRaw(ctx context.Context, key, raw string) error {
	_, err := s.DB.ExecContext(ctx, `INSERT INTO settings(key, value, updated_at) VALUES(?,?,?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`,
		key, raw, stamp(s.now()))
	return err
}
