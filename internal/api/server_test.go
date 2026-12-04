package api

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/oc-products/barney/internal/store"
)

func testServer(t *testing.T) (*Server, http.Handler) {
	t.Helper()
	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i + 7)
	}
	st, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "api.db"), key, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	srv := &Server{Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Store: st}
	return srv, New(srv.Log, st, nil, nil, nil, nil, nil, nil)
}

func TestEmptyStateIsZeroed(t *testing.T) {
	srv, _ := testServer(t)
	st, err := srv.buildState(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if st.Onboarded || st.SetupStep != 0 || st.Paused {
		t.Fatalf("empty state should be fresh: %+v", st)
	}
	if len(st.Companies) != 0 || len(st.Offers) != 0 || len(st.Outbox) != 0 || len(st.Templates) != 0 {
		t.Fatal("empty database must not fabricate demo data")
	}
	if st.ICP.Industries == nil || st.Mailboxes == nil || st.Events == nil {
		t.Fatal("empty arrays must marshal as [], not null")
	}
}

func TestDiscoverEnqueuesExactlyOnce(t *testing.T) {
	_, h := testServer(t)
	post := func() *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/discover", strings.NewReader("{}"))
		req.Header.Set("content-type", "application/json")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	if rec := post(); rec.Code != http.StatusAccepted {
		t.Fatalf("first discover: %d %s", rec.Code, rec.Body.String())
	}
	if rec := post(); rec.Code != http.StatusConflict {
		t.Fatalf("second discover must be 409, got %d", rec.Code)
	}
}

func TestHealthAndStateHTTP(t *testing.T) {
	_, h := testServer(t)
	for _, path := range []string{"/healthz", "/api/v1/ui/state"} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: %d", path, rec.Code)
		}
	}
	req := httptest.NewRequest(http.MethodGet, "/api/v1/ui/state", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	var state uiState
	if err := json.Unmarshal(rec.Body.Bytes(), &state); err != nil {
		t.Fatal(err)
	}
	if state.SetupStep != 0 || state.Onboarded {
		t.Fatalf("unexpected state: %+v", state)
	}
}
