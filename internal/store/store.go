// Package store owns the SQLite database: schema, settings, secrets and every
// query the API and the agent use.
package store

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"database/sql"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"

	"github.com/oc-products/barney/internal/domain"
)

//go:embed schema.sql
var schemaFS embed.FS

// TimeFormat is the single on-wire timestamp format. All times are UTC.
const TimeFormat = time.RFC3339

// Now is overridable in tests.
var Now = func() time.Time { return time.Now().UTC() }

func stamp(t time.Time) string { return t.UTC().Format(TimeFormat) }

// ParseStamp parses a stored timestamp; empty or invalid values are zero.
func ParseStamp(s string) time.Time {
	t, err := time.Parse(TimeFormat, s)
	if err != nil {
		return time.Time{}
	}
	return t
}

// Store wraps the database handle and the AES key used for secrets.
type Store struct {
	DB     *sql.DB
	Path   string
	log    *slog.Logger
	box    cipher.AEAD
	nowFn  func() time.Time
	closed bool
}

// Open creates the database directory, snapshots an existing database before
// migrating, applies the schema idempotently and seeds the first project.
func Open(ctx context.Context, path string, key []byte, log *slog.Logger) (*Store, error) {
	if log == nil {
		log = slog.Default()
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, fmt.Errorf("store: data dir: %w", err)
	}
	if info, err := os.Stat(path); err == nil && info.Size() > 0 {
		if err := snapshot(path, filepath.Join(filepath.Dir(path), "backups"), "pre-migrate"); err != nil {
			log.Warn("pre-migrate snapshot failed", "error", err)
		}
	}
	dsn := "file:" + path + "?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)&_time_format=sqlite"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("store: open: %w", err)
	}
	db.SetMaxOpenConns(1) // modernc + WAL: one writer, no lock churn
	s := &Store{DB: db, Path: path, log: log, nowFn: Now}
	if len(key) != 32 {
		return nil, fmt.Errorf("store: master key must be 32 bytes (got %d)", len(key))
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	s.box, err = cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	if err := s.migrate(ctx); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) migrate(ctx context.Context) error {
	schema, err := schemaFS.ReadFile("schema.sql")
	if err != nil {
		return err
	}
	if _, err := s.DB.ExecContext(ctx, string(schema)); err != nil {
		return fmt.Errorf("store: migrate: %w", err)
	}
	return s.seed(ctx)
}

// Close releases the database handle.
func (s *Store) Close() error {
	if s == nil || s.closed {
		return nil
	}
	s.closed = true
	return s.DB.Close()
}

func (s *Store) now() time.Time {
	if s.nowFn != nil {
		return s.nowFn().UTC()
	}
	return Now().UTC()
}

// snapshot copies the database file into dir. It is a plain file copy: v1 runs
// one process and one writer, and the copy is taken before migrations.
func snapshot(src, dir, label string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	dest := filepath.Join(dir, fmt.Sprintf("%s-%s.db", label, time.Now().UTC().Format("20060102-150405")))
	out, err := os.OpenFile(dest, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// Backup writes a consistent snapshot of the live database and returns its
// path. WAL is checkpointed first so the main file is complete.
func (s *Store) Backup(ctx context.Context) (string, error) {
	if _, err := s.DB.ExecContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE)"); err != nil {
		return "", err
	}
	dir := filepath.Join(filepath.Dir(s.Path), "backups")
	if err := snapshot(s.Path, dir, "backup"); err != nil {
		return "", err
	}
	matches, _ := filepath.Glob(filepath.Join(dir, "backup-*.db"))
	if len(matches) == 0 {
		return "", errors.New("backup: no file written")
	}
	latest := matches[0]
	for _, m := range matches[1:] {
		if m > latest {
			latest = m
		}
	}
	return latest, nil
}

// ---------------------------------------------------------------- settings

// ICP is the editable ideal-customer profile. The JSON keys are what the
// dashboard renders.
type ICP struct {
	Industries []string `json:"industries"`
	Size       string   `json:"size"`
	Titles     []string `json:"titles"`
	Geo        []string `json:"geo"`
	Triggers   []string `json:"triggers"`
	Exclude    []string `json:"exclude"`
}

// Offer is one sellable angle.
type Offer struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	On     bool   `json:"on"`
	Angle  string `json:"angle"`
	Signal string `json:"signal"`
	Proof  string `json:"proof"`
	CTA    string `json:"cta"`
}

// Setup marks wizard progress and completion.
type Setup struct {
	Step      int    `json:"step"`
	Completed bool   `json:"completed"`
	Domain    string `json:"domain"`
}

// Sending is the guardrail block. Defaults are deliberate: approval on, a
// credit budget and a bounce kill switch.
type Sending struct {
	Paused          bool    `json:"paused"`
	PauseReason     string  `json:"pause_reason"`
	MaxCredits      int     `json:"max_credits"`
	DailySends      int     `json:"daily_sends"`
	PerCompanyDay   int     `json:"per_company_per_day"`
	BounceKill      float64 `json:"bounce_kill"`
	QuietStart      string  `json:"quiet_start"`
	QuietEnd        string  `json:"quiet_end"`
	Timezone        string  `json:"timezone"`
	PostalAddress   string  `json:"postal_address"`
	OptOut          string  `json:"optout"`
	CatchAll        bool    `json:"catch_all"`
	StopOnReply     bool    `json:"stop_on_reply"`
	RequireApproval bool    `json:"require_approval"`
	SendWindow      string  `json:"send_window"`
}

// Usage is the credit/token ledger summary the sidebar shows.
type Usage struct {
	SerperRequests int     `json:"serper_requests"`
	EnrichCredits  float64 `json:"enrich_credits"`
	LLMTokens      int     `json:"llm_tokens"`
	LastBalance    float64 `json:"last_balance"`
}

func (s *Store) GetSetting(ctx context.Context, key string, out any) error {
	var raw string
	err := s.DB.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, key).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if err != nil {
		return err
	}
	return unmarshalJSON(raw, out)
}

func (s *Store) SetSetting(ctx context.Context, key string, value any) error {
	raw, err := marshalJSON(value)
	if err != nil {
		return err
	}
	_, err = s.DB.ExecContext(ctx, `INSERT INTO settings(key, value, updated_at) VALUES(?,?,?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`,
		key, raw, stamp(s.now()))
	return err
}

// Settings returns ICP, offers, setup, sending and product text in one read
// path. Missing rows yield the defaults, so an empty database is usable.
func (s *Store) Settings(ctx context.Context) (icp ICP, offers []Offer, setup Setup, sending Sending, product string, err error) {
	offers = []Offer{}
	_ = s.GetSetting(ctx, "icp", &icp)
	_ = s.GetSetting(ctx, "offers", &offers)
	_ = s.GetSetting(ctx, "setup", &setup)
	_ = s.GetSetting(ctx, "product", &product)
	if e := s.GetSetting(ctx, "sending", &sending); e != nil {
		sending = defaultSending()
	}
	if offers == nil {
		offers = []Offer{}
	}
	return icp, offers, setup, sending, product, nil
}

func defaultSending() Sending {
	return Sending{
		MaxCredits: 100, DailySends: 50, PerCompanyDay: 2, BounceKill: 5,
		QuietStart: "22:00", QuietEnd: "07:00", Timezone: "Asia/Kolkata",
		OptOut:          `Not interested? Reply "no thanks" and I won't email again.`,
		RequireApproval: true, StopOnReply: true, SendWindow: "09:00-17:00",
	}
}

// seed writes the single active project and the settings defaults. It never
// invents companies, prospects or sequences.
func (s *Store) seed(ctx context.Context) error {
	now := stamp(s.now())
	// Seed only missing keys. Overwriting here would wipe the operator's ICP,
	// offers and wizard position on every restart.
	defaults := []struct {
		key   string
		value any
	}{
		{"sending", defaultSending()},
		{"icp", ICP{Industries: []string{}, Titles: []string{}, Geo: []string{}, Triggers: []string{}, Exclude: []string{}}},
		{"offers", []Offer{}},
		{"setup", Setup{}},
		{"usage", Usage{}},
		{"signals", map[string]string{}},
	}
	for _, item := range defaults {
		if err := s.seedSetting(ctx, item.key, item.value); err != nil {
			return err
		}
	}
	var n int
	if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM projects`).Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		_, err := s.DB.ExecContext(ctx, `INSERT INTO projects(id, name, domain, active, created_at) VALUES(?,?,?,?,?)`,
			domain.NewID("p"), "", "", 1, now)
		return err
	}
	return nil
}

func (s *Store) seedSetting(ctx context.Context, key string, value any) error {
	var exists int
	if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM settings WHERE key = ?`, key).Scan(&exists); err != nil {
		return err
	}
	if exists > 0 {
		return nil
	}
	return s.SetSetting(ctx, key, value)
}

// ---------------------------------------------------------------- secrets

func (s *Store) encrypt(plain []byte) ([]byte, error) {
	nonce := make([]byte, s.box.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	return s.box.Seal(nonce, nonce, plain, nil), nil
}

func (s *Store) decrypt(b []byte) ([]byte, error) {
	n := s.box.NonceSize()
	if len(b) < n {
		return nil, errors.New("store: secret too short")
	}
	return s.box.Open(nil, b[:n], b[n:], nil)
}

// PutSecret stores a plaintext integration key encrypted with AES-GCM.
func (s *Store) PutSecret(ctx context.Context, name, value string) error {
	ct, err := s.encrypt([]byte(strings.TrimSpace(value)))
	if err != nil {
		return err
	}
	_, err = s.DB.ExecContext(ctx, `INSERT INTO secrets(name, ciphertext, updated_at) VALUES(?,?,?)
		ON CONFLICT(name) DO UPDATE SET ciphertext = excluded.ciphertext, updated_at = excluded.updated_at`,
		name, ct, stamp(s.now()))
	return err
}

// DeleteSecret removes a key. Used for short-lived connection probes.
func (s *Store) DeleteSecret(ctx context.Context, name string) error {
	_, err := s.DB.ExecContext(ctx, `DELETE FROM secrets WHERE name = ?`, name)
	return err
}

// GetSecret returns a stored key, or "" when absent.
func (s *Store) GetSecret(ctx context.Context, name string) string {
	var ct []byte
	if err := s.DB.QueryRowContext(ctx, `SELECT ciphertext FROM secrets WHERE name = ?`, name).Scan(&ct); err != nil {
		return ""
	}
	plain, err := s.decrypt(ct)
	if err != nil {
		s.log.Warn("secret decrypt failed", "name", name)
		return ""
	}
	return string(plain)
}

// SecretNames lists stored key names.
func (s *Store) SecretNames(ctx context.Context) map[string]bool {
	out := map[string]bool{}
	rows, err := s.DB.QueryContext(ctx, `SELECT name FROM secrets`)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var n string
		if rows.Scan(&n) == nil {
			out[n] = true
		}
	}
	return out
}

// Credential returns secretJSON by name, decoded, for mailbox credentials.
func (s *Store) Credential(ctx context.Context, name string) (string, bool) {
	v := s.GetSecret(ctx, name)
	return v, v != ""
}

// EnvOrSecret resolves a key from the environment first, then the encrypted
// store. This is the only place provider keys enter the process.
func (s *Store) EnvOrSecret(ctx context.Context, name string) string {
	if v := strings.TrimSpace(os.Getenv(name)); v != "" {
		return v
	}
	return s.GetSecret(ctx, name)
}

// usage helpers

func (s *Store) AddUsage(ctx context.Context, provider, model string, credits float64, tokens int, cost float64) {
	_, _ = s.DB.ExecContext(ctx, `INSERT INTO usage_events(provider, model, credits, tokens, cost, created_at) VALUES(?,?,?,?,?,?)`,
		provider, model, credits, tokens, cost, stamp(s.now()))
}

func (s *Store) Usage(ctx context.Context) Usage {
	var u Usage
	_ = s.DB.QueryRowContext(ctx, `SELECT COALESCE(SUM(credits),0), COALESCE(SUM(tokens),0) FROM usage_events`).Scan(&u.EnrichCredits, &u.LLMTokens)
	var raw string
	if err := s.DB.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = 'usage'`).Scan(&raw); err == nil {
		_ = unmarshalJSON(raw, &u)
	}
	return u
}

// RecordBalance stores the last known provider balance for the sidebar.
func (s *Store) RecordBalance(ctx context.Context, balance float64) {
	u := s.Usage(ctx)
	u.LastBalance = balance
	_ = s.SetSetting(ctx, "usage", u)
}

// --------------------------------------------------------------- json glue

func marshalJSON(v any) (string, error) {
	b, err := json.Marshal(v)
	return string(b), err
}

func unmarshalJSON(raw string, out any) error {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	return json.Unmarshal([]byte(raw), out)
}
