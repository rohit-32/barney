package agent

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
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
	// Pin the clock midday so the test does not depend on wall-clock time.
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
	var prog store.DiscoveryProgress
	if err := st.GetSetting(ctx, store.DiscoverProgressKey, &prog); err != nil {
		t.Fatalf("discovery progress not stored: %v", err)
	}
	if prog.Status != "done" || prog.Kept != 1 || prog.Total == 0 || prog.Step != prog.Total {
		t.Fatalf("unexpected discovery progress: %+v", prog)
	}
}

type fakeFailSearch struct{ calls int }

func (f *fakeFailSearch) Search(_ context.Context, _ string) ([]SearchResult, error) {
	f.calls++
	return nil, errors.New("serper down")
}

// discoverTestAgent builds an agent on a fresh store with an ICP ready and
// the clock pinned midday (outside default quiet hours), as in the test above.
func discoverTestAgent(t *testing.T, search Searcher) (context.Context, *store.Store, *Agent) {
	t.Helper()
	ctx := context.Background()
	key := make([]byte, 32)
	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "agent.db"), key, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	_ = st.SetSetting(ctx, "icp", store.ICP{Industries: []string{"SaaS"}, Geo: []string{"Germany"}})
	_ = st.SetSetting(ctx, "setup", store.Setup{Step: 3, Completed: true})
	a, err := New(st, search, nil, NewWriter(nil), nil, nil, nil, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	a.Now = func() time.Time { return time.Date(2026, 3, 2, 12, 0, 0, 0, time.UTC) }
	return ctx, st, a
}

func discoverJobRow(t *testing.T, st *store.Store) store.Job {
	t.Helper()
	var j store.Job
	err := st.DB.QueryRowContext(context.Background(), `SELECT id, kind, subject_id, status, run_at, attempts, lease_until, last_error, created_at FROM jobs WHERE kind = 'discover' ORDER BY created_at DESC LIMIT 1`).
		Scan(&j.ID, &j.Kind, &j.SubjectID, &j.Status, &j.RunAt, &j.Attempts, &j.LeaseUntil, &j.LastError, &j.CreatedAt)
	if err != nil {
		t.Fatalf("read discover job: %v", err)
	}
	return j
}

// TestDiscoverFailureRetriesJob: when every search fails, the queued job must
// go back to pending with the error recorded (retry after backoff) — not be
// retired as done, and last_discover must stay unset so discovery is not
// suppressed for six hours.
func TestDiscoverFailureRetriesJob(t *testing.T) {
	ctx, st, a := discoverTestAgent(t, &fakeFailSearch{})
	search := a.Search.(*fakeFailSearch)
	job, err := st.EnqueueJob(ctx, "discover", "", time.Time{})
	if err != nil {
		t.Fatal(err)
	}

	state, err := a.Run(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if state.Action != ActionDiscover {
		t.Fatalf("want discover, got %s (%s)", state.Action, state.Reason)
	}
	row := discoverJobRow(t, st)
	if row.ID != job.ID || row.Status != "pending" || row.Attempts != 1 {
		t.Fatalf("failed job must be pending for retry with one attempt: %+v", row)
	}
	if !strings.Contains(row.LastError, "serper down") {
		t.Fatalf("job last_error = %q, want the search failure", row.LastError)
	}
	var lastDiscover string
	_ = st.GetSetting(ctx, "last_discover", &lastDiscover)
	if lastDiscover != "" {
		t.Fatalf("last_discover set on total failure: %q", lastDiscover)
	}
	var prog store.DiscoveryProgress
	if err := st.GetSetting(ctx, store.DiscoverProgressKey, &prog); err != nil {
		t.Fatalf("discovery progress not stored: %v", err)
	}
	if prog.Status != "retrying" || !strings.Contains(prog.Message, "serper down") {
		t.Fatalf("failed run should show retrying progress: %+v", prog)
	}

	// The job is now waiting out its backoff: the next run must not search
	// again (manual pending suppresses the automatic path).
	calls := search.calls
	state, err = a.Run(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if state.Action != ActionIdle {
		t.Fatalf("want idle during backoff, got %s", state.Action)
	}
	if search.calls != calls {
		t.Fatal("search ran during job backoff")
	}
}

// TestDiscoverSuccessFinishesJob: a successful run completes the queued job
// exactly once and records last_discover.
func TestDiscoverSuccessFinishesJob(t *testing.T) {
	search := &fakeSearch{results: []SearchResult{{Title: "Acme — payments", Link: "https://www.acme.com/about"}}}
	ctx, st, a := discoverTestAgent(t, search)
	job, err := st.EnqueueJob(ctx, "discover", "", time.Time{})
	if err != nil {
		t.Fatal(err)
	}

	state, err := a.Run(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if state.Action != ActionDiscover {
		t.Fatalf("want discover, got %s (%s)", state.Action, state.Reason)
	}
	row := discoverJobRow(t, st)
	if row.ID != job.ID || row.Status != "done" || row.Attempts != 1 {
		t.Fatalf("successful job must be done after one attempt: %+v", row)
	}
	var lastDiscover string
	_ = st.GetSetting(ctx, "last_discover", &lastDiscover)
	if lastDiscover == "" {
		t.Fatal("last_discover not set on success")
	}
}

func TestSearchSwitchAvailability(t *testing.T) {
	ctx := context.Background()
	sw := NewSearchSwitch(nil)
	if sw.Available() {
		t.Fatal("empty switch must be unavailable")
	}
	if _, err := sw.Search(ctx, "q"); err == nil {
		t.Fatal("search on empty switch must error, not panic")
	}
	sw.Set(&fakeSearch{results: []SearchResult{{Title: "Acme", Link: "https://acme.com"}}})
	if !sw.Available() {
		t.Fatal("switch with client must be available")
	}
	results, err := sw.Search(ctx, "q")
	if err != nil || len(results) != 1 {
		t.Fatalf("forwarded search = %+v, %v", results, err)
	}
	sw.Set(nil)
	if sw.Available() {
		t.Fatal("switch cleared with nil must be unavailable")
	}
	var nilSwitch *SearchSwitch
	if nilSwitch.Available() {
		t.Fatal("nil switch must be unavailable, not panic")
	}
}

// TestDiscoverPicksUpProviderAddedLater: a discovery job queued before any
// Serper key exists stays pending and unclaimed; once the key is saved in
// Settings (the switch is Set, no restart), the next run discovers and
// completes the job.
func TestDiscoverPicksUpProviderAddedLater(t *testing.T) {
	switcher := NewSearchSwitch(nil)
	ctx, st, a := discoverTestAgent(t, switcher)
	job, err := st.EnqueueJob(ctx, "discover", "", time.Time{})
	if err != nil {
		t.Fatal(err)
	}

	state, err := a.Run(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if state.Action != ActionDiscover {
		t.Fatalf("want discover, got %s (%s)", state.Action, state.Reason)
	}
	row := discoverJobRow(t, st)
	if row.ID != job.ID || row.Status != "pending" || row.Attempts != 0 {
		t.Fatalf("job must wait unclaimed without a provider: %+v", row)
	}

	// Key saved in Settings: main rebuilds the client and Sets the switch.
	switcher.Set(&fakeSearch{results: []SearchResult{{Title: "Acme — payments", Link: "https://www.acme.com/about"}}})
	state, err = a.Run(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if state.Action != ActionDiscover {
		t.Fatalf("want discover after hot swap, got %s (%s)", state.Action, state.Reason)
	}
	row = discoverJobRow(t, st)
	if row.ID != job.ID || row.Status != "done" || row.Attempts != 1 {
		t.Fatalf("job must finish after hot swap: %+v", row)
	}
	if _, err := st.CompanyByDomain(ctx, "acme.com"); err != nil {
		t.Fatalf("acme should be discovered after hot swap: %v", err)
	}
}

// TestDiscoverWithoutProviderKeepsJobUnclaimed: with no search provider the
// queued job stays pending and untouched (no attempts burned), ready for when
// a key is configured.
func TestDiscoverWithoutProviderKeepsJobUnclaimed(t *testing.T) {
	ctx, st, a := discoverTestAgent(t, nil)
	job, err := st.EnqueueJob(ctx, "discover", "", time.Time{})
	if err != nil {
		t.Fatal(err)
	}

	state, err := a.Run(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if state.Action != ActionDiscover {
		t.Fatalf("want discover, got %s (%s)", state.Action, state.Reason)
	}
	row := discoverJobRow(t, st)
	if row.ID != job.ID || row.Status != "pending" || row.Attempts != 0 || row.LastError != "" {
		t.Fatalf("job must stay pending and unclaimed: %+v", row)
	}
}

// TestQueuedDiscoveryNotStarvedByPoll: with a mailbox configured, poll is
// due on every heartbeat (its 5-minute window is shorter than the 15-minute
// tick). A queued discovery job must get the next run instead of being
// preempted forever, and poll must regain the slot afterwards.
func TestQueuedDiscoveryNotStarvedByPoll(t *testing.T) {
	search := &fakeSearch{results: []SearchResult{{Title: "Acme — payments", Link: "https://www.acme.com/about"}}}
	ctx, st, a := discoverTestAgent(t, search)
	if _, err := st.InsertMailbox(ctx, store.Mailbox{Provider: "imap", Email: "owner@example.com"}); err != nil {
		t.Fatal(err)
	}
	job, err := st.EnqueueJob(ctx, "discover", "", time.Time{})
	if err != nil {
		t.Fatal(err)
	}

	state, err := a.Run(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if state.Action != ActionPoll {
		t.Fatalf("first heartbeat should poll, got %s (%s)", state.Action, state.Reason)
	}
	if row := discoverJobRow(t, st); row.ID != job.ID || row.Status != "pending" {
		t.Fatalf("discovery job must stay pending during the poll slot: %+v", row)
	}

	state, err = a.Run(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if state.Action != ActionDiscover {
		t.Fatalf("queued discovery was starved by poll: got %s (%s)", state.Action, state.Reason)
	}
	if row := discoverJobRow(t, st); row.ID != job.ID || row.Status != "done" {
		t.Fatalf("discovery job must finish after its slot: %+v", row)
	}
	if _, err := st.CompanyByDomain(ctx, "acme.com"); err != nil {
		t.Fatalf("acme should be discovered: %v", err)
	}

	state, err = a.Run(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if state.Action != ActionPoll {
		t.Fatalf("poll should resume after discovery, got %s (%s)", state.Action, state.Reason)
	}
}

// TestQuietHoursOnlyStopSends: quiet hours belong to the sending rules; they
// must not block discovery or inbox work overnight.
func TestQuietHoursOnlyStopSends(t *testing.T) {
	search := &fakeSearch{results: []SearchResult{{Title: "Acme — payments", Link: "https://www.acme.com/about"}}}
	ctx, st, a := discoverTestAgent(t, search)
	a.Now = func() time.Time { return time.Date(2026, 3, 2, 23, 30, 0, 0, time.UTC) }
	if _, err := st.EnqueueJob(ctx, "discover", "", time.Time{}); err != nil {
		t.Fatal(err)
	}
	state, err := a.Run(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if state.Action != ActionDiscover {
		t.Fatalf("quiet hours must not block discovery, got %s (%s)", state.Action, state.Reason)
	}
}
