package logs

import (
	"context"
	"errors"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func openTest(t *testing.T) (*Store, context.Context) {
	t.Helper()
	st, err := Open(filepath.Join(t.TempDir(), "logs.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st, context.Background()
}

func TestHandlerRedactsSecretsAndMapsColumns(t *testing.T) {
	st, ctx := openTest(t)
	log := slog.New(NewHandler(st, nil)).With("source", "api")
	log.Error("request failed",
		"event", "http.request",
		"request_id", "req-1",
		"actor", "admin",
		"duration_ms", 17,
		"needs_you", true,
		"password", "hunter2",
		"api_key", "sk-live-secret",
		"safe", "ok",
		"error", errors.New("boom"),
	)

	page, err := st.Query(ctx, Filter{})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Rows) != 1 {
		t.Fatalf("got %d rows, want 1", len(page.Rows))
	}
	row := page.Rows[0]
	if row.Source != "api" || row.Event != "http.request" || row.RequestID != "req-1" ||
		row.Actor != "admin" || row.DurationMs != 17 || !row.NeedsYou || row.Level != "error" {
		t.Fatalf("mapped row = %+v", row)
	}
	for _, secret := range []string{"hunter2", "sk-live-secret"} {
		if strings.Contains(row.Meta, secret) {
			t.Fatalf("secret %q leaked into meta: %s", secret, row.Meta)
		}
	}
	if !strings.Contains(row.Meta, "[redacted]") || !strings.Contains(row.Meta, `"safe":"ok"`) || !strings.Contains(row.Meta, `"error":"boom"`) {
		t.Fatalf("meta = %s", row.Meta)
	}
}

func TestQueryFiltersAndPagination(t *testing.T) {
	st, ctx := openTest(t)
	rows := []Row{
		{At: "2026-01-01T00:00:00Z", Level: "info", Source: "worker", Event: "worker.run", Message: "first run", ProjectID: "p1"},
		{At: "2026-01-01T00:01:00Z", Level: "warn", Source: "worker", Event: "worker.run", Message: "second run", ProjectID: "p1"},
		{At: "2026-01-01T00:02:00Z", Level: "error", Source: "http", Event: "http.request", Message: "third run", ProjectID: "p2", NeedsYou: true},
		{At: "2026-01-01T00:03:00Z", Level: "info", Source: "audit", Event: "approve", Message: "draft approved", ProjectID: "p1"},
	}
	for _, row := range rows {
		if err := st.Add(ctx, row); err != nil {
			t.Fatal(err)
		}
	}
	page, err := st.Query(ctx, Filter{Limit: 2})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Rows) != 2 || page.Rows[0].Message != "draft approved" || page.Rows[1].Message != "third run" {
		t.Fatalf("first page = %+v", page)
	}
	if page.NextBeforeID == 0 {
		t.Fatal("expected next cursor")
	}
	older, err := st.Query(ctx, Filter{Limit: 2, BeforeID: page.NextBeforeID})
	if err != nil {
		t.Fatal(err)
	}
	if len(older.Rows) != 2 || older.Rows[0].Message != "second run" || older.Rows[1].Message != "first run" {
		t.Fatalf("older page = %+v", older)
	}
	onlyWorker, err := st.Query(ctx, Filter{Source: "worker", Level: "warn"})
	if err != nil || len(onlyWorker.Rows) != 1 || onlyWorker.Rows[0].Message != "second run" {
		t.Fatalf("worker filter = %+v err=%v", onlyWorker, err)
	}
	needs := true
	flagged, err := st.Query(ctx, Filter{NeedsYou: &needs})
	if err != nil || len(flagged.Rows) != 1 || flagged.Rows[0].ProjectID != "p2" {
		t.Fatalf("needs filter = %+v err=%v", flagged, err)
	}
	search, err := st.Query(ctx, Filter{Q: "second"})
	if err != nil || len(search.Rows) != 1 || search.Rows[0].Message != "second run" {
		t.Fatalf("search = %+v err=%v", search, err)
	}
	byProject, err := st.Query(ctx, Filter{ProjectID: "p1", Limit: 10})
	if err != nil || len(byProject.Rows) != 3 {
		t.Fatalf("project filter = %+v err=%v", byProject, err)
	}
}

func TestPruneByAgeAndMaxRows(t *testing.T) {
	st, ctx := openTest(t)
	old := Row{At: "2025-12-01T00:00:00Z", Source: "audit", Message: "old"}
	newer := Row{At: "2026-01-03T00:00:00Z", Source: "audit", Message: "newer"}
	newest := Row{At: "2026-01-04T00:00:00Z", Source: "audit", Message: "newest"}
	for _, row := range []Row{old, newer, newest} {
		if err := st.Add(ctx, row); err != nil {
			t.Fatal(err)
		}
	}
	page, _ := st.Query(ctx, Filter{})
	if len(page.Rows) != 3 {
		t.Fatalf("setup rows = %d, want 3", len(page.Rows))
	}
	before := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
	if err := st.Prune(ctx, before, 0); err != nil {
		t.Fatal(err)
	}
	page, _ = st.Query(ctx, Filter{})
	if len(page.Rows) != 2 {
		t.Fatalf("after age prune got %d rows, want 2", len(page.Rows))
	}
	if err := st.Prune(ctx, before, 1); err != nil {
		t.Fatal(err)
	}
	page, _ = st.Query(ctx, Filter{})
	if len(page.Rows) != 1 || page.Rows[0].Message != "newest" {
		t.Fatalf("after max prune = %+v", page.Rows)
	}
}
