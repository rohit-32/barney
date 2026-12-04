package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/oc-products/barney/internal/domain"
)

// ActiveProject returns the row the dashboard shows.
func (s *Store) ActiveProject(ctx context.Context) (Project, error) {
	var p Project
	var active int
	err := s.DB.QueryRowContext(ctx, `SELECT id, name, domain, active FROM projects ORDER BY active DESC, created_at LIMIT 1`).
		Scan(&p.ID, &p.Name, &p.Domain, &active)
	if err != nil {
		return p, err
	}
	p.Active = active == 1
	return p, nil
}

// SaveProject updates the active project in place.
func (s *Store) SaveProject(ctx context.Context, name, dom string) error {
	p, err := s.ActiveProject(ctx)
	if err != nil {
		return err
	}
	_, err = s.DB.ExecContext(ctx, `UPDATE projects SET name = ?, domain = ? WHERE id = ?`, name, dom, p.ID)
	return err
}

// NewProject creates and activates a project. v1 keeps one data set; the row
// exists so setup state belongs to a named workspace.
func (s *Store) NewProject(ctx context.Context, name, dom string) (Project, error) {
	p := Project{ID: domain.NewID("p"), Name: name, Domain: dom, Active: true}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return p, err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `UPDATE projects SET active = 0`); err != nil {
		return p, err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO projects(id, name, domain, active, created_at) VALUES(?,?,?,1,?)`,
		p.ID, p.Name, p.Domain, stamp(s.now())); err != nil {
		return p, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM settings WHERE key IN ('icp','offers','setup','product')`); err != nil {
		return p, err
	}
	if err := tx.Commit(); err != nil {
		return p, err
	}
	if err := s.seedProjectSettings(ctx); err != nil {
		return p, err
	}
	return p, nil
}

func (s *Store) seedProjectSettings(ctx context.Context) error {
	_ = s.SetSetting(ctx, "icp", ICP{Industries: []string{}, Titles: []string{}, Geo: []string{}, Triggers: []string{}, Exclude: []string{}})
	_ = s.SetSetting(ctx, "offers", []Offer{})
	_ = s.SetSetting(ctx, "product", "")
	return s.SetSetting(ctx, "setup", Setup{})
}

// -------------------------------------------------------------- companies

// UpsertCompany inserts a company by domain and reports whether it was new.
func (s *Store) UpsertCompany(ctx context.Context, domainName, name, status string) (Company, bool, error) {
	d, ok := domain.NormalizeDomain(domainName)
	if !ok {
		return Company{}, false, fmt.Errorf("invalid domain %q", domainName)
	}
	now := stamp(s.now())
	id := domain.NewID("c")
	res, err := s.DB.ExecContext(ctx, `INSERT INTO companies(id, domain, name, status, created_at, updated_at)
		VALUES(?,?,?,?,?,?) ON CONFLICT(domain) DO NOTHING`, id, d, name, status, now, now)
	if err != nil {
		return Company{}, false, err
	}
	affected, _ := res.RowsAffected()
	c, err := s.CompanyByDomain(ctx, d)
	return c, affected > 0, err
}

// CompanyByDomain looks a company up by normalised domain.
func (s *Store) CompanyByDomain(ctx context.Context, d string) (Company, error) {
	var c Company
	err := s.DB.QueryRowContext(ctx, `SELECT id, name, domain, size, geo, score, status, reason, created_at FROM companies WHERE domain = ?`, d).
		Scan(&c.ID, &c.Name, &c.Domain, &c.Size, &c.Geo, &c.Score, &c.Status, &c.Reason, &c.CreatedAt)
	return c, err
}

// CompanyByID loads one company.
func (s *Store) CompanyByID(ctx context.Context, id string) (Company, error) {
	var c Company
	err := s.DB.QueryRowContext(ctx, `SELECT id, name, domain, size, geo, score, status, reason, created_at FROM companies WHERE id = ?`, id).
		Scan(&c.ID, &c.Name, &c.Domain, &c.Size, &c.Geo, &c.Score, &c.Status, &c.Reason, &c.CreatedAt)
	return c, err
}

// UpdateCompanyProfile writes the profiler's findings and advances status.
func (s *Store) UpdateCompanyProfile(ctx context.Context, id, name string, size int, geo, status string, score int) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE companies SET name = ?, size = ?, geo = ?, status = ?, score = ?, updated_at = ? WHERE id = ?`,
		name, size, geo, status, score, stamp(s.now()), id)
	return err
}

// ListCompanies returns non-excluded companies, best first.
func (s *Store) ListCompanies(ctx context.Context) ([]Company, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT id, name, domain, size, geo, score, status, reason, created_at
		FROM companies WHERE status != 'excluded' ORDER BY score DESC, name LIMIT 500`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanCompanies(rows)
}

// ExcludedCompanies lists filtered domains with the reason they never enter
// the pipeline.
func (s *Store) ExcludedCompanies(ctx context.Context) ([]Company, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT id, name, domain, size, geo, score, status, reason, created_at
		FROM companies WHERE status = 'excluded' ORDER BY name LIMIT 200`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanCompanies(rows)
}

func scanCompanies(rows *sql.Rows) ([]Company, error) {
	defer rows.Close()
	var out []Company
	for rows.Next() {
		var c Company
		if err := rows.Scan(&c.ID, &c.Name, &c.Domain, &c.Size, &c.Geo, &c.Score, &c.Status, &c.Reason, &c.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// CompaniesByStatus returns up to limit companies in one status, best first.
func (s *Store) CompaniesByStatus(ctx context.Context, status string, limit int) ([]Company, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT id, name, domain, size, geo, score, status, reason, created_at
		FROM companies WHERE status = ? ORDER BY score DESC, created_at LIMIT ?`, status, limit)
	if err != nil {
		return nil, err
	}
	return scanCompanies(rows)
}

// CompanyCounts returns counts keyed by status.
func (s *Store) CompanyCounts(ctx context.Context) map[string]int {
	out := map[string]int{}
	rows, err := s.DB.QueryContext(ctx, `SELECT status, COUNT(*) FROM companies GROUP BY status`)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var st string
		var n int
		if rows.Scan(&st, &n) == nil {
			out[st] = n
		}
	}
	return out
}

// AddObservation inserts a signal, ignoring duplicates.
func (s *Store) AddObservation(ctx context.Context, companyID, code, value, evidence string, confidence float64) error {
	_, err := s.DB.ExecContext(ctx, `INSERT INTO observations(id, company_id, signal_code, value_text, confidence, evidence, observed_at)
		VALUES(?,?,?,?,?,?,?) ON CONFLICT(company_id, signal_code, value_text) DO UPDATE SET
		confidence = MAX(confidence, excluded.confidence), observed_at = excluded.observed_at`,
		domain.NewID("ob"), companyID, code, value, confidence, evidence, stamp(s.now()))
	return err
}

// Observations returns a company's signals, strongest first.
func (s *Store) Observations(ctx context.Context, companyID string) ([]Observation, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT id, company_id, signal_code, value_text, confidence, evidence, observed_at
		FROM observations WHERE company_id = ? ORDER BY confidence DESC, observed_at DESC`, companyID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Observation
	for rows.Next() {
		var o Observation
		if err := rows.Scan(&o.ID, &o.CompanyID, &o.Code, &o.Value, &o.Confidence, &o.Evidence, &o.ObservedAt); err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

// ObservationCounts returns hit counts per signal code.
func (s *Store) ObservationCounts(ctx context.Context) map[string]int {
	out := map[string]int{}
	rows, err := s.DB.QueryContext(ctx, `SELECT signal_code, COUNT(*) FROM observations GROUP BY signal_code`)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var code string
		var n int
		if rows.Scan(&code, &n) == nil {
			out[code] = n
		}
	}
	return out
}

// --------------------------------------------------------------- prospects

// UpsertProspect inserts a person, deduped by (company_id, email), and returns
// the stored row.
func (s *Store) UpsertProspect(ctx context.Context, p Prospect) (Prospect, bool, error) {
	p.Email = strings.ToLower(strings.TrimSpace(p.Email))
	if p.Email == "" {
		return p, false, errors.New("prospect: empty email")
	}
	if p.Status == "" {
		p.Status = "new"
	}
	if p.EmailStatus == "" {
		p.EmailStatus = "unknown"
	}
	if p.ID == "" {
		p.ID = domain.NewID("pr")
	}
	res, err := s.DB.ExecContext(ctx, `INSERT INTO prospects(id, company_id, name, title, email, email_status, score, status, linkedin_url, created_at)
		VALUES(?,?,?,?,?,?,?,?,?,?) ON CONFLICT(company_id, email) DO NOTHING`,
		p.ID, p.CompanyID, p.Name, p.Title, p.Email, p.EmailStatus, p.Score, p.Status, p.LinkedIn, stamp(s.now()))
	if err != nil {
		return p, false, err
	}
	affected, _ := res.RowsAffected()
	stored, err := s.prospectByEmail(ctx, p.CompanyID, p.Email)
	return stored, affected > 0, err
}

func (s *Store) prospectByEmail(ctx context.Context, companyID, email string) (Prospect, error) {
	var p Prospect
	err := s.DB.QueryRowContext(ctx, `SELECT id, company_id, name, title, email, email_status, score, status, linkedin_url, created_at
		FROM prospects WHERE company_id = ? AND email = ?`, companyID, email).
		Scan(&p.ID, &p.CompanyID, &p.Name, &p.Title, &p.Email, &p.EmailStatus, &p.Score, &p.Status, &p.LinkedIn, &p.CreatedAt)
	return p, err
}

// ProspectByEmail finds a person across companies by address.
func (s *Store) ProspectByEmail(ctx context.Context, email string) (Prospect, error) {
	var p Prospect
	err := s.DB.QueryRowContext(ctx, `SELECT p.id, p.company_id, p.name, p.title, p.email, p.email_status, p.score, p.status,
		p.linkedin_url, p.created_at, COALESCE(c.name,''), COALESCE(c.domain,'')
		FROM prospects p LEFT JOIN companies c ON c.id = p.company_id
		WHERE p.email = ? ORDER BY p.score DESC LIMIT 1`, strings.ToLower(email)).
		Scan(&p.ID, &p.CompanyID, &p.Name, &p.Title, &p.Email, &p.EmailStatus, &p.Score, &p.Status, &p.LinkedIn, &p.CreatedAt, &p.Company, &p.Domain)
	return p, err
}

// ProspectByID loads one person.
func (s *Store) ProspectByID(ctx context.Context, id string) (Prospect, error) {
	var p Prospect
	err := s.DB.QueryRowContext(ctx, `SELECT p.id, p.company_id, p.name, p.title, p.email, p.email_status, p.score, p.status,
		p.linkedin_url, p.created_at, COALESCE(c.name,''), COALESCE(c.domain,'')
		FROM prospects p LEFT JOIN companies c ON c.id = p.company_id WHERE p.id = ?`, id).
		Scan(&p.ID, &p.CompanyID, &p.Name, &p.Title, &p.Email, &p.EmailStatus, &p.Score, &p.Status, &p.LinkedIn, &p.CreatedAt, &p.Company, &p.Domain)
	return p, err
}

// ProspectsByCompany returns ranked people at one company.
func (s *Store) ProspectsByCompany(ctx context.Context, companyID string) ([]Prospect, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT id, company_id, name, title, email, email_status, score, status, linkedin_url, created_at
		FROM prospects WHERE company_id = ? ORDER BY score DESC, name`, companyID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Prospect
	for rows.Next() {
		var p Prospect
		if err := rows.Scan(&p.ID, &p.CompanyID, &p.Name, &p.Title, &p.Email, &p.EmailStatus, &p.Score, &p.Status, &p.LinkedIn, &p.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// UpdateProspectVerification stores validation result and status.
func (s *Store) UpdateProspectVerification(ctx context.Context, id, emailStatus, status string, score int) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE prospects SET email_status = ?, status = ?, score = ? WHERE id = ?`,
		emailStatus, status, score, id)
	return err
}

// VerifiedProspectsForCompanies returns contactable people, best first.
func (s *Store) VerifiedProspectsForCompanies(ctx context.Context, companyIDs []string) ([]Prospect, error) {
	if len(companyIDs) == 0 {
		return nil, nil
	}
	ph := strings.TrimSuffix(strings.Repeat("?,", len(companyIDs)), ",")
	args := make([]any, len(companyIDs))
	for i, id := range companyIDs {
		args[i] = id
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT p.id, p.company_id, p.name, p.title, p.email, p.email_status, p.score, p.status,
		p.linkedin_url, p.created_at, COALESCE(c.name,''), COALESCE(c.domain,'')
		FROM prospects p JOIN companies c ON c.id = p.company_id
		WHERE p.company_id IN (`+ph+`) AND p.email_status IN ('verified','risky')
		ORDER BY p.score DESC`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Prospect
	for rows.Next() {
		var p Prospect
		if err := rows.Scan(&p.ID, &p.CompanyID, &p.Name, &p.Title, &p.Email, &p.EmailStatus, &p.Score, &p.Status, &p.LinkedIn, &p.CreatedAt, &p.Company, &p.Domain); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// ProspectStats returns prospect totals.
func (s *Store) ProspectStats(ctx context.Context) (total, verified int) {
	_ = s.DB.QueryRowContext(ctx, `SELECT COUNT(*), COALESCE(SUM(email_status = 'verified'),0) FROM prospects`).Scan(&total, &verified)
	return
}

// --------------------------------------------------------------- timestamps

func (s *Store) nowStamp() string { return stamp(s.now()) }
