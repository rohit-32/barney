package agent

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"github.com/oc-products/barney/internal/store"
)

type fakeSearch struct {
	results []SearchResult
	queries []string
}

func (f *fakeSearch) Search(_ context.Context, query string) ([]SearchResult, error) {
	f.queries = append(f.queries, query)
	return f.results, nil
}

// TestDiscoverNodeWithFakeSearch drives the compiled graph end to end with a
// fake provider: one ICP search, one kept company, one filtered agency.
func TestDiscoverNodeWithFakeSearch(t *testing.T) {
	ctx := context.Background()
	key := make([]byte, 32)
	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "agent.db"), key, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	_ = st.SetSetting(ctx, "icp", store.ICP{Industries: []string{"SaaS"}, Geo: []string{"Germany"}})
	_ = st.SetSetting(ctx, "setup", store.Setup{Step: 3, Completed: true})

	search := &fakeSearch{results: []SearchResult{
		{Title: "Acme — payments", Link: "https://www.acme.com/about"},
		{Title: "Bramble Creative Agency", Link: "https://bramble.studio"},
		{Title: "LinkedIn directory", Link: "https://linkedin.com/company/acme"},
	}}
	a, err := New(st, search, nil, NewWriter(nil), nil, nil, nil, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	// Pin the clock: the default guards keep quiet hours 22:00-07:00, and this
	// test asserts discovery, which any real wall clock could suppress.
	a.Now = func() time.Time { return time.Date(2026, 3, 2, 12, 0, 0, 0, time.UTC) }
	state, err := a.Run(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if state.Action != ActionDiscover {
		t.Fatalf("want discover, got %s (%s)", state.Action, state.Reason)
	}
	acme, err := st.CompanyByDomain(ctx, "acme.com")
	if err != nil || acme.Status != "new" {
		t.Fatalf("acme should be queued for profiling: %+v err=%v", acme, err)
	}
	bramble, err := st.CompanyByDomain(ctx, "bramble.studio")
	if err != nil || bramble.Status != "excluded" {
		t.Fatalf("agency should be excluded: %+v err=%v", bramble, err)
	}
	if len(search.queries) == 0 {
		t.Fatal("no query reached the fake searcher")
	}
}
