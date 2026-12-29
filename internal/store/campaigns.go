package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/oc-products/barney/internal/domain"
)

// InsertTemplate stores a sequence.
func (s *Store) InsertTemplate(ctx context.Context, name, offer string, steps []TemplateStep) (string, error) {
	raw, err := marshalJSON(steps)
	if err != nil {
		return "", err
	}
	id := domain.NewID("t")
	_, err = s.DB.ExecContext(ctx, `INSERT INTO templates(id, name, offer, steps, created_at) VALUES(?,?,?,?,?)`,
		id, name, offer, raw, stamp(s.now()))
	if err != nil {
		return "", err
	}
	if _, err := s.EnsureCampaign(ctx, id); err != nil {
		return "", err
	}
	return id, nil
}

// ListTemplates returns sequences with their run state.
func (s *Store) ListTemplates(ctx context.Context) ([]Template, error) {
	// A template is "running" only when it has an enabled campaign that actually
	// holds drafts. InsertTemplate creates the campaign row up front, so row
	// presence alone would label an untouched sequence as running.
	rows, err := s.DB.QueryContext(ctx, `SELECT t.id, t.name, t.offer, t.steps, t.created_at,
		COALESCE((SELECT COUNT(*) FROM campaigns c
			WHERE c.template_id = t.id AND c.status = 'active'
			AND EXISTS (SELECT 1 FROM outbox o WHERE o.campaign_id = c.id)),0)
		FROM templates t ORDER BY t.created_at, t.name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Template
	for rows.Next() {
		var t Template
		var steps string
		var active int
		if err := rows.Scan(&t.ID, &t.Name, &t.Offer, &steps, &t.CreatedAt, &active); err != nil {
			return nil, err
		}
		_ = unmarshalJSON(steps, &t.Steps)
		if t.Steps == nil {
			t.Steps = []TemplateStep{}
		}
		t.On = active > 0
		out = append(out, t)
	}
	return out, rows.Err()
}

// GetTemplate loads one sequence.
func (s *Store) GetTemplate(ctx context.Context, id string) (Template, error) {
	var t Template
	var steps string
	err := s.DB.QueryRowContext(ctx, `SELECT id, name, offer, steps, created_at FROM templates WHERE id = ?`, id).
		Scan(&t.ID, &t.Name, &t.Offer, &steps, &t.CreatedAt)
	if err != nil {
		return t, err
	}
	_ = unmarshalJSON(steps, &t.Steps)
	return t, nil
}

// TemplateForOffer finds the sequence attached to an offer.
func (s *Store) TemplateForOffer(ctx context.Context, offer string) (Template, error) {
	var id string
	err := s.DB.QueryRowContext(ctx, `SELECT id FROM templates WHERE offer = ? ORDER BY created_at LIMIT 1`, offer).Scan(&id)
	if err != nil {
		return Template{}, err
	}
	return s.GetTemplate(ctx, id)
}

// EnsureCampaign creates the run row for a template if it does not exist and
// returns its id.
func (s *Store) EnsureCampaign(ctx context.Context, templateID string) (string, error) {
	var id string
	err := s.DB.QueryRowContext(ctx, `SELECT id FROM campaigns WHERE template_id = ? ORDER BY created_at LIMIT 1`, templateID).Scan(&id)
	if err == nil {
		return id, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return "", err
	}
	id = domain.NewID("ca")
	// A fresh sequence is paused: it holds nobody, so calling it running is a lie
	// and the operator never asked for it to start.
	_, err = s.DB.ExecContext(ctx, `INSERT INTO campaigns(id, template_id, status, sequence, created_at) VALUES(?,?, 'paused', '[]', ?)`,
		id, templateID, stamp(s.now()))
	return id, err
}

// UpdateTemplate rewrites a template's editable fields.
func (s *Store) UpdateTemplate(ctx context.Context, id, name, offer string, steps []TemplateStep) error {
	raw, err := marshalJSON(steps)
	if err != nil {
		return err
	}
	res, err := s.DB.ExecContext(ctx, `UPDATE templates SET name = ?, offer = ?, steps = ? WHERE id = ?`, name, offer, raw, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// DeleteTemplate removes a sequence together with its campaigns and drafts.
func (s *Store) DeleteTemplate(ctx context.Context, id string) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	res, err := tx.ExecContext(ctx, `DELETE FROM templates WHERE id = ?`, id)
	if err != nil {
		_ = tx.Rollback()
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		_ = tx.Rollback()
		return sql.ErrNoRows
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM outbox WHERE campaign_id IN (SELECT id FROM campaigns WHERE template_id = ?)`, id); err != nil {
		_ = tx.Rollback()
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM campaigns WHERE template_id = ?`, id); err != nil {
		_ = tx.Rollback()
		return err
	}
	return tx.Commit()
}

// TemplatesWithStats returns templates and their enrolment/reply numbers.
func (s *Store) TemplatesWithStats(ctx context.Context) ([]Template, map[string]int, map[string]string, error) {
	tpls, err := s.ListTemplates(ctx)
	if err != nil {
		return nil, nil, nil, err
	}
	enrolled := map[string]int{}
	rate := map[string]string{}
	rows, err := s.DB.QueryContext(ctx, `SELECT ca.template_id, COUNT(DISTINCT o.prospect_id),
		COALESCE(SUM(o.status='sent'),0),
		COALESCE((SELECT COUNT(*) FROM inbound_messages im JOIN prospects p ON p.id = im.prospect_id
			JOIN outbox ox ON ox.prospect_id = p.id WHERE im.kind='reply' AND ox.campaign_id = ca.id),0)
		FROM campaigns ca LEFT JOIN outbox o ON o.campaign_id = ca.id GROUP BY ca.template_id`)
	if err != nil {
		return tpls, enrolled, rate, nil
	}
	defer rows.Close()
	for rows.Next() {
		var tid string
		var n, sent, replies int
		if rows.Scan(&tid, &n, &sent, &replies) != nil {
			continue
		}
		enrolled[tid] = n
		if sent > 0 {
			rate[tid] = percent(replies, sent)
		} else {
			rate[tid] = "—"
		}
	}
	return tpls, enrolled, rate, nil
}

func percent(part, total int) string {
	if total == 0 {
		return "—"
	}
	return fmt.Sprintf("%.1f%%", float64(part)/float64(total)*100)
}

// SetCampaignStatus updates every campaign for a template (the dashboard's
// running switch). It accepts a campaign id or a template id.
func (s *Store) SetCampaignStatus(ctx context.Context, id, status string) error {
	res, err := s.DB.ExecContext(ctx, `UPDATE campaigns SET status = ? WHERE id = ?`, status, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n > 0 {
		return nil
	}
	_, err = s.DB.ExecContext(ctx, `UPDATE campaigns SET status = ? WHERE template_id = ?`, status, id)
	return err
}

// CampaignByID loads one campaign.
func (s *Store) CampaignByID(ctx context.Context, id string) (Campaign, error) {
	var c Campaign
	err := s.DB.QueryRowContext(ctx, `SELECT id, template_id, status, sequence, created_at FROM campaigns WHERE id = ?`, id).
		Scan(&c.ID, &c.TemplateID, &c.Status, &c.Sequence, &c.CreatedAt)
	return c, err
}

// TemplateIDForCampaign resolves either an id or a template id to a campaign.
func (s *Store) TemplateIDForCampaign(ctx context.Context, id string) string {
	var templateID string
	if err := s.DB.QueryRowContext(ctx, `SELECT template_id FROM campaigns WHERE id = ?`, id).Scan(&templateID); err == nil {
		return templateID
	}
	return id
}
