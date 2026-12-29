package agent

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/oc-products/barney/internal/enrich"
	"github.com/oc-products/barney/internal/store"
)

type fakePeople struct {
	limit  int
	calls  int
	people []enrich.Person
}

func (f *fakePeople) DomainSearch(_ context.Context, _ []string, limit int) ([]enrich.Person, error) {
	f.limit = limit
	f.calls++
	return f.people, nil
}

func (f *fakePeople) Validate(_ context.Context, _ string) (enrich.Validation, error) {
	return enrich.Validation{Result: "valid", Status: "valid"}, nil
}

func (f *fakePeople) ReverseLookup(_ context.Context, _ string) (enrich.Person, error) {
	return enrich.Person{}, nil
}

func (f *fakePeople) Balance(_ context.Context) (float64, error) { return 1, nil }

// The on-demand "Find another" path stores verified people, asks for more than
// the first batch on a repeat, and does not duplicate existing rows.
func TestEnrichCompanyStoresNewVerifiedPeople(t *testing.T) {
	ctx := context.Background()
	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i + 9)
	}
	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "enrich.db"), key, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	c, _, err := st.UpsertCompany(ctx, "acme.com", "Acme", "profiled")
	if err != nil {
		t.Fatal(err)
	}
	people := &fakePeople{people: []enrich.Person{
		{Name: "Ada", Title: "CTO", Email: "ada@acme.com"},
		{Name: "Bob", Title: "VP Eng", Email: "bob@acme.com"},
	}}
	a, err := New(st, nil, people, NewWriter(nil), nil, nil, nil, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	found, verified, err := a.EnrichCompany(ctx, c.ID)
	if err != nil {
		t.Fatal(err)
	}
	if found != 2 || verified != 2 {
		t.Fatalf("found=%d verified=%d, want 2/2", found, verified)
	}
	if people.limit != 5 {
		t.Fatalf("first limit = %d, want 5", people.limit)
	}
	prospects, err := st.ProspectsByCompany(ctx, c.ID)
	if err != nil || len(prospects) != 2 {
		t.Fatalf("prospects = %d err=%v, want 2", len(prospects), err)
	}
	found, verified, err = a.EnrichCompany(ctx, c.ID)
	if err != nil {
		t.Fatal(err)
	}
	if found != 0 || verified != 0 || people.limit != 7 {
		t.Fatalf("repeat found=%d verified=%d limit=%d, want 0/0/7", found, verified, people.limit)
	}
	if people.calls != 2 {
		t.Fatalf("calls = %d, want 2", people.calls)
	}
}
