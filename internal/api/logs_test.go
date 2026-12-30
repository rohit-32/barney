package api

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/oc-products/barney/internal/logs"
)

func TestLogsEndpointsAndPollingExclusion(t *testing.T) {
	srv, h, token := testServer(t)
	ls, err := logs.Open(filepath.Join(t.TempDir(), "logs.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ls.Close() })
	srv.Logs = ls
	srv.Store.Logs = ls
	srv.Log = slog.New(logs.NewHandler(ls, nil))
	ctx := context.Background()

	srv.Store.AddEvent(ctx, "settings", "offers updated", false)
	srv.Store.AddEvent(ctx, "reply", "needs review", true)

	rec := doRequest(h, token, http.MethodGet, "/api/v1/admin/logs?needs_you=true&source=audit", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("logs = %d %s", rec.Code, rec.Body.String())
	}
	var page struct {
		Logs []logs.Row `json:"logs"`
		Next int64      `json:"next_before_id"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	if len(page.Logs) != 1 || page.Logs[0].Message != "needs review" || !page.Logs[0].NeedsYou {
		t.Fatalf("filtered logs = %+v", page.Logs)
	}

	rec = doRequest(h, token, http.MethodGet, "/api/v1/admin/logs?level=bogus", "")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("bad level = %d, want 400", rec.Code)
	}

	httpBefore, _ := ls.Query(ctx, logs.Filter{Source: "http", Limit: 100})
	rec = doRequest(h, token, http.MethodGet, "/api/v1/ui/state", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("state = %d %s", rec.Code, rec.Body.String())
	}
	httpAfter, _ := ls.Query(ctx, logs.Filter{Source: "http", Limit: 100})
	for _, row := range httpAfter.Rows {
		if strings.Contains(row.Meta, "/api/v1/ui/state") {
			t.Fatalf("state poll was logged: %+v", row)
		}
	}
	if len(httpAfter.Rows) != len(httpBefore.Rows) {
		t.Fatalf("state poll added %d http rows", len(httpAfter.Rows)-len(httpBefore.Rows))
	}

	rec = doRequest(h, token, http.MethodGet, "/api/v1/admin/logs/export?source=audit", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("export = %d %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Header().Get("Content-Disposition"), "barney-logs.csv") {
		t.Fatalf("content-disposition = %q", rec.Header().Get("Content-Disposition"))
	}
	body := rec.Body.String()
	if !strings.Contains(body, "offers updated") || !strings.Contains(body, "needs review") || !strings.Contains(body, "needs_you") {
		t.Fatalf("export body missing rows:\n%s", body)
	}

	rec = doRequest(h, "", http.MethodGet, "/api/v1/admin/logs", "")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated logs = %d, want 401", rec.Code)
	}
}
