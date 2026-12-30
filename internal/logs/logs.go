// Package logs is the shared admin log store. API and worker processes append
// to one SQLite file so the dashboard can inspect every project from one place.
package logs

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	_ "modernc.org/sqlite"
)

const (
	timeFormat   = time.RFC3339
	maxValueLen  = 2048
	maxMetaBytes = 8192
)

const schema = `
CREATE TABLE IF NOT EXISTS logs (
  id          INTEGER PRIMARY KEY AUTOINCREMENT,
  at          TEXT NOT NULL,
  level       TEXT NOT NULL,
  source      TEXT NOT NULL,
  event       TEXT NOT NULL DEFAULT '',
  message     TEXT NOT NULL,
  project_id  TEXT NOT NULL DEFAULT '',
  request_id  TEXT NOT NULL DEFAULT '',
  actor       TEXT NOT NULL DEFAULT '',
  duration_ms INTEGER NOT NULL DEFAULT 0,
  needs_you   INTEGER NOT NULL DEFAULT 0,
  meta        TEXT NOT NULL DEFAULT '{}'
);
CREATE INDEX IF NOT EXISTS logs_at ON logs(id DESC);
CREATE INDEX IF NOT EXISTS logs_level_at ON logs(level, id DESC);
CREATE INDEX IF NOT EXISTS logs_source_at ON logs(source, id DESC);
CREATE INDEX IF NOT EXISTS logs_project_at ON logs(project_id, id DESC);
`

// Row is one persisted log line.
type Row struct {
	ID         int64  `json:"id"`
	At         string `json:"at"`
	Level      string `json:"level"`
	Source     string `json:"source"`
	Event      string `json:"event"`
	Message    string `json:"message"`
	ProjectID  string `json:"project_id"`
	RequestID  string `json:"request_id"`
	Actor      string `json:"actor"`
	DurationMs int64  `json:"duration_ms"`
	NeedsYou   bool   `json:"needs_you"`
	Meta       string `json:"meta"`
}

// Filter selects log rows, newest first.
type Filter struct {
	Level     string
	Source    string
	ProjectID string
	Q         string
	NeedsYou  *bool
	Since     time.Time
	Until     time.Time
	BeforeID  int64
	Limit     int
}

// Page is one keyset-paginated result.
type Page struct {
	Rows         []Row `json:"logs"`
	NextBeforeID int64 `json:"next_before_id"`
}

// Store owns the log database.
type Store struct {
	db  *sql.DB
	now func() time.Time
}

// Open creates the log database and applies its schema.
func Open(path string) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, fmt.Errorf("logs: data dir: %w", err)
	}
	dsn := "file:" + path + "?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_time_format=sqlite"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("logs: open: %w", err)
	}
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(schema); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("logs: migrate: %w", err)
	}
	_ = os.Chmod(path, 0o600)
	return &Store{db: db, now: func() time.Time { return time.Now().UTC() }}, nil
}

func stamp(t time.Time) string { return t.UTC().Format(timeFormat) }

// Add appends one row. Empty timestamp, level and source get defaults.
func (s *Store) Add(ctx context.Context, row Row) error {
	if s == nil || s.db == nil {
		return errors.New("logs: not open")
	}
	if row.At == "" {
		row.At = stamp(s.now())
	}
	if row.Level == "" {
		row.Level = "info"
	}
	if row.Source == "" {
		row.Source = "system"
	}
	if row.Meta == "" {
		row.Meta = "{}"
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO logs(at, level, source, event, message, project_id, request_id, actor, duration_ms, needs_you, meta)
		VALUES(?,?,?,?,?,?,?,?,?,?,?)`,
		row.At, truncate(row.Level), truncate(row.Source), truncate(row.Event), truncate(row.Message),
		row.ProjectID, row.RequestID, row.Actor, row.DurationMs, boolInt(row.NeedsYou), row.Meta)
	return err
}

func boolInt(v bool) int {
	if v {
		return 1
	}
	return 0
}

// Query returns newest-first rows and the cursor for the next older page.
func (s *Store) Query(ctx context.Context, f Filter) (Page, error) {
	page := Page{Rows: []Row{}}
	if s == nil || s.db == nil {
		return page, errors.New("logs: not open")
	}
	limit := f.Limit
	if limit <= 0 {
		limit = 100
	}
	if limit > 1000 {
		limit = 1000
	}
	var where []string
	var args []any
	add := func(cond string, vals ...any) {
		where = append(where, cond)
		args = append(args, vals...)
	}
	if f.Level != "" {
		add("level = ?", f.Level)
	}
	if f.Source != "" {
		add("source = ?", f.Source)
	}
	if f.ProjectID != "" {
		add("project_id = ?", f.ProjectID)
	}
	if f.NeedsYou != nil {
		add("needs_you = ?", boolInt(*f.NeedsYou))
	}
	if !f.Since.IsZero() {
		add("at >= ?", stamp(f.Since))
	}
	if !f.Until.IsZero() {
		add("at <= ?", stamp(f.Until))
	}
	if f.BeforeID > 0 {
		add("id < ?", f.BeforeID)
	}
	if q := strings.TrimSpace(f.Q); q != "" {
		pattern := "%" + escapeLike(q) + "%"
		add(`(message LIKE ? ESCAPE '\' OR event LIKE ? ESCAPE '\' OR meta LIKE ? ESCAPE '\')`, pattern, pattern, pattern)
	}
	query := `SELECT id, at, level, source, event, message, project_id, request_id, actor, duration_ms, needs_you, meta FROM logs`
	if len(where) > 0 {
		query += " WHERE " + strings.Join(where, " AND ")
	}
	query += " ORDER BY id DESC LIMIT ?"
	args = append(args, limit+1)
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return page, err
	}
	defer rows.Close()
	for rows.Next() {
		var r Row
		var needs int
		if err := rows.Scan(&r.ID, &r.At, &r.Level, &r.Source, &r.Event, &r.Message,
			&r.ProjectID, &r.RequestID, &r.Actor, &r.DurationMs, &needs, &r.Meta); err != nil {
			return page, err
		}
		r.NeedsYou = needs == 1
		page.Rows = append(page.Rows, r)
	}
	if err := rows.Err(); err != nil {
		return page, err
	}
	if len(page.Rows) > limit {
		page.Rows = page.Rows[:limit]
		page.NextBeforeID = page.Rows[len(page.Rows)-1].ID
	}
	return page, nil
}

func escapeLike(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return r.Replace(s)
}

// Prune deletes rows older than before and keeps at most maxRows newest rows.
// Zero before or non-positive maxRows disables that bound.
func (s *Store) Prune(ctx context.Context, before time.Time, maxRows int) error {
	if s == nil || s.db == nil {
		return errors.New("logs: not open")
	}
	if !before.IsZero() {
		if _, err := s.db.ExecContext(ctx, `DELETE FROM logs WHERE at < ?`, stamp(before)); err != nil {
			return err
		}
	}
	if maxRows > 0 {
		if _, err := s.db.ExecContext(ctx, `DELETE FROM logs WHERE id NOT IN (SELECT id FROM logs ORDER BY id DESC LIMIT ?)`, maxRows); err != nil {
			return err
		}
	}
	return nil
}

// StartPrune runs retention on start and hourly until ctx is done. Pruning is
// best-effort and never blocks logging.
func (s *Store) StartPrune(ctx context.Context, retention time.Duration, maxRows int) {
	if s == nil {
		return
	}
	prune := func() {
		pctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		before := time.Time{}
		if retention > 0 {
			before = s.now().Add(-retention)
		}
		_ = s.Prune(pctx, before, maxRows)
	}
	prune()
	go func() {
		ticker := time.NewTicker(time.Hour)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				prune()
			}
		}
	}()
}

// Close releases the database handle.
func (s *Store) Close() error {
	if s == nil || s.db == nil {
		return nil
	}
	return s.db.Close()
}

// Handler implements slog.Handler, fanning records to stdout and the database.
// Attribute values containing credentials are redacted before persistence.
type Handler struct {
	store *Store
	out   slog.Handler
	attrs []slog.Attr
	group string
}

// NewHandler wraps an optional stdout handler with the database handler.
func NewHandler(store *Store, out slog.Handler) slog.Handler {
	return &Handler{store: store, out: out}
}

func (h *Handler) Enabled(ctx context.Context, level slog.Level) bool {
	if h.out != nil && h.out.Enabled(ctx, level) {
		return true
	}
	return h.store != nil && level >= slog.LevelInfo
}

func (h *Handler) WithAttrs(attrs []slog.Attr) slog.Handler {
	nh := *h
	nh.attrs = append([]slog.Attr(nil), h.attrs...)
	for _, a := range attrs {
		if h.group != "" && a.Key != "" {
			a.Key = h.group + "." + a.Key
		}
		nh.attrs = append(nh.attrs, a)
	}
	if h.out != nil {
		nh.out = h.out.WithAttrs(attrs)
	}
	return &nh
}

func (h *Handler) WithGroup(name string) slog.Handler {
	nh := *h
	if name != "" {
		if nh.group != "" {
			nh.group += "."
		}
		nh.group += name
	}
	if h.out != nil {
		nh.out = h.out.WithGroup(name)
	}
	return &nh
}

func (h *Handler) Handle(ctx context.Context, r slog.Record) error {
	if h.out != nil && h.out.Enabled(ctx, r.Level) {
		_ = h.out.Handle(ctx, r)
	}
	if h.store == nil {
		return nil
	}
	row := Row{
		At:      stamp(r.Time),
		Level:   levelName(r.Level),
		Message: r.Message,
	}
	meta := map[string]any{}
	var consume func(prefix string, a slog.Attr)
	consume = func(prefix string, a slog.Attr) {
		a.Value = a.Value.Resolve()
		key := a.Key
		if prefix != "" && key != "" {
			key = prefix + "." + key
		}
		if key != "" && isSecretKey(strings.ToLower(key)) {
			meta[key] = "[redacted]"
			return
		}
		if a.Value.Kind() == slog.KindGroup {
			for _, child := range a.Value.Group() {
				consume(key, child)
			}
			return
		}
		if key == "" {
			return
		}
		switch key {
		case "source":
			if v := valueString(a.Value); v != "" {
				row.Source = v
			}
			return
		case "event":
			row.Event = valueString(a.Value)
			return
		case "project_id":
			row.ProjectID = valueString(a.Value)
			return
		case "request_id":
			row.RequestID = valueString(a.Value)
			return
		case "actor":
			row.Actor = valueString(a.Value)
			return
		case "duration_ms":
			row.DurationMs = valueInt64(a.Value)
			return
		case "needs_you":
			row.NeedsYou = valueBool(a.Value)
			return
		}
		meta[key] = valueAny(a.Value)
	}
	for _, a := range h.attrs {
		consume("", a)
	}
	r.Attrs(func(a slog.Attr) bool {
		consume(h.group, a)
		return true
	})
	if row.Source == "" {
		row.Source = "system"
	}
	if len(meta) > 0 {
		if raw, err := json.Marshal(meta); err == nil {
			if len(raw) > maxMetaBytes {
				raw = []byte(`{"truncated":true}`)
			}
			row.Meta = string(raw)
		}
	}
	if row.Meta == "" {
		row.Meta = "{}"
	}
	if err := h.store.Add(ctx, row); err != nil {
		// Never recurse through logging: the DB may be the failing component.
		fmt.Fprintf(os.Stderr, "logs: write failed: %v\n", err)
	}
	return nil
}

func isSecretKey(key string) bool {
	for _, part := range []string{"password", "passwd", "token", "secret", "authorization", "cookie", "credential", "api_key", "apikey"} {
		if strings.Contains(key, part) {
			return true
		}
	}
	return key == "key"
}

func levelName(level slog.Level) string {
	switch {
	case level >= slog.LevelError:
		return "error"
	case level >= slog.LevelWarn:
		return "warn"
	case level >= slog.LevelInfo:
		return "info"
	default:
		return "debug"
	}
}

func valueString(v slog.Value) string {
	return truncate(fmt.Sprint(v.Any()))
}

func valueAny(v slog.Value) any {
	switch v.Kind() {
	case slog.KindString:
		return truncate(v.String())
	case slog.KindInt64:
		return v.Int64()
	case slog.KindUint64:
		return v.Uint64()
	case slog.KindFloat64:
		return v.Float64()
	case slog.KindBool:
		return v.Bool()
	case slog.KindTime:
		return v.Time().UTC().Format(timeFormat)
	case slog.KindDuration:
		return v.Duration().String()
	default:
		return truncate(fmt.Sprint(v.Any()))
	}
}

func valueInt64(v slog.Value) int64 {
	switch v.Kind() {
	case slog.KindInt64:
		return v.Int64()
	case slog.KindUint64:
		return int64(v.Uint64())
	case slog.KindFloat64:
		return int64(v.Float64())
	case slog.KindDuration:
		return v.Duration().Milliseconds()
	default:
		n, _ := strconv.ParseInt(strings.TrimSpace(fmt.Sprint(v.Any())), 10, 64)
		return n
	}
}

func valueBool(v slog.Value) bool {
	switch v.Kind() {
	case slog.KindBool:
		return v.Bool()
	default:
		b, _ := strconv.ParseBool(strings.TrimSpace(fmt.Sprint(v.Any())))
		return b
	}
}

func truncate(s string) string {
	if utf8.RuneCountInString(s) <= maxValueLen {
		return s
	}
	r := []rune(s)
	return string(r[:maxValueLen]) + "…"
}
