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
	searchCalls int
	searchErr   error
	leads       []enrich.LeadFinderLead
	revealIDs   [][]string
	revealEmail map[string]string

	domainNoEmailCalls int
	domainPeople       []enrich.Person
	domainErr          error

	findEmails map[string]string
	findCalls  []string

	validated []string
}

func (f *fakePeople) DomainSearch(context.Context, []string, int) ([]enrich.Person, error) {
	return nil, nil
}

func (f *fakePeople) DomainSearchNoEmail(_ context.Context, _ []string, _ int) ([]enrich.Person, error) {
	f.domainNoEmailCalls++
	return f.domainPeople, f.domainErr
}

func (f *fakePeople) SearchLeads(_ context.Context, _ enrich.LeadSearchQuery) ([]enrich.LeadFinderLead, bool, error) {
	f.searchCalls++
	if f.searchErr != nil {
		return nil, false, f.searchErr
	}
	return f.leads, false, nil
}

func (f *fakePeople) RevealEmails(_ context.Context, ids []string) (map[string]string, error) {
	f.revealIDs = append(f.revealIDs, append([]string(nil), ids...))
	out := map[string]string{}
	for _, id := range ids {
		if email := f.revealEmail[id]; email != "" {
			out[id] = email
		}
	}
	return out, nil
}

func (f *fakePeople) FindEmail(_ context.Context, first, last, _ string) (string, bool, error) {
	name := first + " " + last
	f.findCalls = append(f.findCalls, name)
	email := f.findEmails[name]
	return email, email != "", nil
}

func (f *fakePeople) Validate(_ context.Context, email string) (enrich.Validation, error) {
	f.validated = append(f.validated, email)
	return enrich.Validation{Result: "valid", Status: "valid"}, nil
}

func (f *fakePeople) ReverseLookup(_ context.Context, _ string) (enrich.Person, error) {
	return enrich.Person{}, nil
}

func (f *fakePeople) Balance(_ context.Context) (float64, error) { return 1, nil }

func newEnrichTestStore(t *testing.T) (*store.Store, context.Context) {
	t.Helper()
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
	return st, ctx
}

func newEnrichTestAgent(t *testing.T, st *store.Store, people PeopleFinder) *Agent {
	t.Helper()
	a, err := New(st, nil, people, NewWriter(nil), nil, nil, nil, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	return a
}

// The on-demand "Find another" path stores verified decision makers, reveals
// only the matched titles, and does not duplicate existing rows.
func TestEnrichCompanyStoresAndDedupesDecisionMakers(t *testing.T) {
	st, ctx := newEnrichTestStore(t)
	if err := st.SetSetting(ctx, "icp", store.ICP{Industries: []string{"SaaS"}, Titles: []string{"CTO", "VP Engineering"}}); err != nil {
		t.Fatal(err)
	}
	c, _, err := st.UpsertCompany(ctx, "acme.com", "Acme", "profiled")
	if err != nil {
		t.Fatal(err)
	}
	people := &fakePeople{
		leads: []enrich.LeadFinderLead{
			{ID: "l1", Name: "Ada", Title: "CTO"},
			{ID: "l2", Name: "Bob", Title: "VP of Engineering"},
		},
		revealEmail: map[string]string{"l1": "ada@acme.com", "l2": "bob@acme.com"},
	}
	a := newEnrichTestAgent(t, st, people)

	found, verified, err := a.EnrichCompany(ctx, c.ID)
	if err != nil {
		t.Fatal(err)
	}
	if found != 2 || verified != 2 {
		t.Fatalf("found=%d verified=%d, want 2/2", found, verified)
	}
	if len(people.revealIDs) != 1 || len(people.revealIDs[0]) != 2 {
		t.Fatalf("reveal calls = %v, want one call with 2 ids", people.revealIDs)
	}
	if len(people.validated) != 2 {
		t.Fatalf("validated = %d, want 2", len(people.validated))
	}
	prospects, err := st.ProspectsByCompany(ctx, c.ID)
	if err != nil || len(prospects) != 2 {
		t.Fatalf("prospects = %d err=%v, want 2", len(prospects), err)
	}

	found, verified, err = a.EnrichCompany(ctx, c.ID)
	if err != nil {
		t.Fatal(err)
	}
	if found != 0 || verified != 0 {
		t.Fatalf("repeat found=%d verified=%d, want 0/0", found, verified)
	}
	if people.searchCalls != 2 {
		t.Fatalf("search calls = %d, want 2", people.searchCalls)
	}
	if len(people.revealIDs) != 1 || len(people.validated) != 2 {
		t.Fatalf("repeat must not reveal or validate again: reveal=%v validate=%v", people.revealIDs, people.validated)
	}
}

// Non-matching staff never reach storage or paid validation.
func TestEnrichCompanyDropsNonDecisionMakersBeforeSpending(t *testing.T) {
	st, ctx := newEnrichTestStore(t)
	if err := st.SetSetting(ctx, "icp", store.ICP{Industries: []string{"SaaS"}, Titles: []string{"CTO"}}); err != nil {
		t.Fatal(err)
	}
	c, _, err := st.UpsertCompany(ctx, "acme.com", "Acme", "profiled")
	if err != nil {
		t.Fatal(err)
	}
	people := &fakePeople{
		leads: []enrich.LeadFinderLead{
			{ID: "l1", Name: "Ada", Title: "CTO"},
			{ID: "l2", Name: "Bob", Title: "VP of Sales"},
			{ID: "l3", Name: "Sue", Title: "CTO Assistant"},
			{ID: "l4", Name: "Tom", Title: "Software Engineer"},
		},
		revealEmail: map[string]string{
			"l1": "ada@acme.com", "l2": "bob@acme.com", "l3": "sue@acme.com", "l4": "tom@acme.com",
		},
	}
	a := newEnrichTestAgent(t, st, people)

	found, verified, err := a.EnrichCompany(ctx, c.ID)
	if err != nil {
		t.Fatal(err)
	}
	if found != 1 || verified != 1 {
		t.Fatalf("found=%d verified=%d, want 1/1", found, verified)
	}
	if len(people.revealIDs) != 1 || len(people.revealIDs[0]) != 1 || people.revealIDs[0][0] != "l1" {
		t.Fatalf("revealed %v, want only l1", people.revealIDs)
	}
	if len(people.validated) != 1 || people.validated[0] != "ada@acme.com" {
		t.Fatalf("validated %v, want only ada@acme.com", people.validated)
	}
	prospects, _ := st.ProspectsByCompany(ctx, c.ID)
	if len(prospects) != 1 || prospects[0].Title != "CTO" {
		t.Fatalf("prospects = %+v, want only CTO", prospects)
	}
}

// A key without Lead Finder access falls back to no-email domain search and
// pays Email Finder only for matched titles.
func TestEnrichCompanyFallsBackWhenLeadFinderUnsupported(t *testing.T) {
	st, ctx := newEnrichTestStore(t)
	if err := st.SetSetting(ctx, "icp", store.ICP{Industries: []string{"SaaS"}, Titles: []string{"CTO"}}); err != nil {
		t.Fatal(err)
	}
	c, _, err := st.UpsertCompany(ctx, "acme.com", "Acme", "profiled")
	if err != nil {
		t.Fatal(err)
	}
	people := &fakePeople{
		searchErr: &enrich.APIError{Method: "POST", Path: "/api/v3/lead-finder/search", Status: 404},
		domainPeople: []enrich.Person{
			{Name: "Ada Lovelace", Title: "CTO"},
			{Name: "Grace Hopper", Title: "CTO"},
			{Name: "Bob Smith", Title: "Customer Success Manager"},
		},
		findEmails: map[string]string{"Grace Hopper": "grace@acme.com"},
	}
	a := newEnrichTestAgent(t, st, people)

	found, verified, err := a.EnrichCompany(ctx, c.ID)
	if err != nil {
		t.Fatal(err)
	}
	if people.domainNoEmailCalls != 1 {
		t.Fatalf("domain search calls = %d, want 1", people.domainNoEmailCalls)
	}
	if len(people.findCalls) != 2 || people.findCalls[0] != "Ada Lovelace" || people.findCalls[1] != "Grace Hopper" {
		t.Fatalf("email finder calls = %v, want Ada then Grace", people.findCalls)
	}
	if found != 1 || verified != 1 {
		t.Fatalf("found=%d verified=%d, want 1/1", found, verified)
	}
	if len(people.validated) != 1 || people.validated[0] != "grace@acme.com" {
		t.Fatalf("validated %v, want only grace@acme.com", people.validated)
	}
}
