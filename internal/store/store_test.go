package store

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"testing"
)

func testStore(t *testing.T) *Store {
	t.Helper()
	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i + 1)
	}
	st, err := Open(context.Background(), filepath.Join(t.TempDir(), "test.db"), key, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

// TestApprovalGateAndDedupe proves drafts never send, approval is the only
// gate, and (prospect_id, step) is idempotent.
func TestApprovalGateAndDedupe(t *testing.T) {
	ctx := context.Background()
	st := testStore(t)
	c, _, err := st.UpsertCompany(ctx, "acme.com", "Acme", "profiled")
	if err != nil {
		t.Fatal(err)
	}
	p, _, err := st.UpsertProspect(ctx, Prospect{CompanyID: c.ID, Name: "Ada", Email: "ada@acme.com", EmailStatus: "verified", Status: "verified"})
	if err != nil {
		t.Fatal(err)
	}
	id, created, err := st.InsertDraft(ctx, Draft{ProspectID: p.ID, Step: 1, Subject: "s", Body: "b", Status: "draft"})
	if err != nil || !created {
		t.Fatalf("insert draft: %v created=%v", err, created)
	}
	if _, created, _ := st.InsertDraft(ctx, Draft{ProspectID: p.ID, Step: 1, Subject: "dup", Body: "b"}); created {
		t.Fatal("duplicate (prospect, step) must be ignored")
	}
	due, _ := st.DueApproved(ctx, 10)
	if len(due) != 0 {
		t.Fatalf("drafts must never be due, got %d", len(due))
	}
	if err := st.ApproveOutbox(ctx, id); err != nil {
		t.Fatal(err)
	}
	due, _ = st.DueApproved(ctx, 10)
	if len(due) != 1 {
		t.Fatalf("approved row should be due, got %d", len(due))
	}
	ok, _ := st.ClaimSend(ctx, id)
	if !ok {
		t.Fatal("first claim should win")
	}
	if ok, _ := st.ClaimSend(ctx, id); ok {
		t.Fatal("second claim must not send twice")
	}
}

func TestRejectCancels(t *testing.T) {
	ctx := context.Background()
	st := testStore(t)
	c, _, _ := st.UpsertCompany(ctx, "acme.com", "Acme", "profiled")
	p, _, _ := st.UpsertProspect(ctx, Prospect{CompanyID: c.ID, Name: "Ada", Email: "ada@acme.com"})
	id, _, _ := st.InsertDraft(ctx, Draft{ProspectID: p.ID, Step: 1, Subject: "s", Body: "b"})
	if err := st.RejectOutbox(ctx, id); err != nil {
		t.Fatal(err)
	}
	if err := st.ApproveOutbox(ctx, id); err == nil {
		t.Fatal("cancelled draft must not be approvable")
	}
}

func TestSuppressionEmailAndDomain(t *testing.T) {
	ctx := context.Background()
	st := testStore(t)
	if st.IsSuppressed(ctx, "ada@acme.com") {
		t.Fatal("empty list must not suppress")
	}
	if err := st.AddSuppression(ctx, "ada@acme.com", "email", "opt-out", "inbound"); err != nil {
		t.Fatal(err)
	}
	if !st.IsSuppressed(ctx, "Ada@Acme.com") {
		t.Fatal("email suppression case-insensitive match failed")
	}
	if err := st.AddSuppression(ctx, "acme.com", "domain", "bounce", "sender"); err != nil {
		t.Fatal(err)
	}
	if !st.IsSuppressed(ctx, "other@acme.com") {
		t.Fatal("domain suppression must cover every address")
	}
	if st.IsSuppressed(ctx, "someone@else.com") {
		t.Fatal("unrelated domain must not be suppressed")
	}
}

func TestSecretsEncryptedAndJobConflict(t *testing.T) {
	ctx := context.Background()
	st := testStore(t)
	if err := st.PutSecret(ctx, "ENRICH_API_KEY", "secret-value"); err != nil {
		t.Fatal(err)
	}
	if got := st.GetSecret(ctx, "ENRICH_API_KEY"); got != "secret-value" {
		t.Fatalf("secret round trip: %q", got)
	}
	var raw []byte
	if err := st.Registry.QueryRowContext(ctx, `SELECT ciphertext FROM secrets WHERE name = ?`, "ENRICH_API_KEY").Scan(&raw); err != nil {
		t.Fatal(err)
	}
	if string(raw) == "secret-value" {
		t.Fatal("secret stored in plaintext")
	}
	if _, err := st.EnqueueJob(ctx, "discover", "", st.now()); err != nil {
		t.Fatal(err)
	}
	if _, err := st.EnqueueJob(ctx, "discover", "", st.now()); err != ErrJobExists {
		t.Fatalf("want ErrJobExists, got %v", err)
	}
}

func TestSeedDoesNotOverwriteSettings(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "seed.db")
	key := make([]byte, 32)
	st, err := Open(ctx, path, key, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SetSetting(ctx, "icp", ICP{Industries: []string{"SaaS"}}); err != nil {
		t.Fatal(err)
	}
	if err := st.SetSetting(ctx, "setup", Setup{Step: 2, Completed: true}); err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	st2, err := Open(ctx, path, key, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	defer st2.Close()
	var icp ICP
	var setup Setup
	_ = st2.GetSetting(ctx, "icp", &icp)
	_ = st2.GetSetting(ctx, "setup", &setup)
	if len(icp.Industries) != 1 || icp.Industries[0] != "SaaS" {
		t.Fatalf("ICP was overwritten on reopen: %+v", icp)
	}
	if setup.Step != 2 || !setup.Completed {
		t.Fatalf("setup was overwritten on reopen: %+v", setup)
	}
}

func TestEmptyStateShape(t *testing.T) {
	ctx := context.Background()
	st := testStore(t)
	p, err := st.ActiveProject(ctx)
	if err != nil || p.ID == "" {
		t.Fatalf("seed project: %v", err)
	}
	_, offers, setup, sending, _, _ := st.Settings(ctx)
	if len(offers) != 0 || setup.Completed || !sending.RequireApproval {
		t.Fatal("empty database must not fabricate demo data")
	}
}

// Projects must be fully isolated: a company in A never appears in B, and
// switching back restores A's workspace handle.
func TestProjectsIsolateWorkspaces(t *testing.T) {
	ctx := context.Background()
	st := testStore(t)
	first, err := st.ActiveProject(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.UpsertCompany(ctx, "acme.com", "Acme", "new"); err != nil {
		t.Fatal(err)
	}
	if err := st.SetSetting(ctx, "icp", ICP{Industries: []string{"SaaS"}}); err != nil {
		t.Fatal(err)
	}

	second, err := st.NewProject(ctx, "Second", "second.com")
	if err != nil {
		t.Fatal(err)
	}
	if companies, _ := st.ListCompanies(ctx); len(companies) != 0 {
		t.Fatalf("new project must start empty, got %d companies", len(companies))
	}
	var icp ICP
	_ = st.GetSetting(ctx, "icp", &icp)
	if len(icp.Industries) != 0 {
		t.Fatalf("new project inherited the ICP: %+v", icp)
	}
	if _, _, err := st.UpsertCompany(ctx, "beta.com", "Beta", "new"); err != nil {
		t.Fatal(err)
	}

	if _, err := st.SwitchProject(ctx, first.ID); err != nil {
		t.Fatal(err)
	}
	companies, _ := st.ListCompanies(ctx)
	if len(companies) != 1 || companies[0].Domain != "acme.com" {
		t.Fatalf("project A workspace lost: %+v", companies)
	}
	_ = st.GetSetting(ctx, "icp", &icp)
	if len(icp.Industries) != 1 {
		t.Fatalf("project A settings lost: %+v", icp)
	}
	projects, _ := st.ListProjects(ctx)
	if len(projects) != 2 {
		t.Fatalf("want 2 projects, got %d", len(projects))
	}
	for _, p := range projects {
		if p.Active != (p.ID == first.ID) {
			t.Fatalf("active flag wrong: %+v", p)
		}
	}
	_ = second
}

func TestUpdateAndDeleteProject(t *testing.T) {
	ctx := context.Background()
	st := testStore(t)
	first, err := st.ActiveProject(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.UpsertCompany(ctx, "acme.com", "Acme", "new"); err != nil {
		t.Fatal(err)
	}
	if err := st.DeleteProject(ctx, first.ID); err == nil {
		t.Fatal("the only project must not be deletable")
	}

	second, err := st.NewProject(ctx, "Second", "second.com")
	if err != nil {
		t.Fatal(err)
	}
	p, err := st.UpdateProject(ctx, second.ID, "Renamed", "Sells widgets")
	if err != nil {
		t.Fatal(err)
	}
	if p.Name != "Renamed" || p.Description != "Sells widgets" || !p.Active {
		t.Fatalf("update lost fields: %+v", p)
	}

	// Deleting the active project falls back to the remaining workspace.
	if err := st.DeleteProject(ctx, second.ID); err != nil {
		t.Fatal(err)
	}
	active, err := st.ActiveProject(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if active.ID != first.ID {
		t.Fatalf("expected fallback to %s, got %s", first.ID, active.ID)
	}
	companies, _ := st.ListCompanies(ctx)
	if len(companies) != 1 || companies[0].Domain != "acme.com" {
		t.Fatalf("fallback workspace lost data: %+v", companies)
	}
	if projects, _ := st.ListProjects(ctx); len(projects) != 1 {
		t.Fatalf("delete left %d projects", len(projects))
	}
	if err := st.DeleteProject(ctx, first.ID); err == nil {
		t.Fatal("last project must stay")
	}
}

// The worker opens child stores per project and closes them. That must not
// close the shared registry handle that the API keeps using.
func TestChildStoreCloseKeepsParentUsable(t *testing.T) {
	ctx := context.Background()
	st := testStore(t)
	p, err := st.ActiveProject(ctx)
	if err != nil {
		t.Fatal(err)
	}
	child, err := st.ProjectStore(ctx, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := child.Close(); err != nil {
		t.Fatalf("child close: %v", err)
	}
	if _, err := st.ListProjects(ctx); err != nil {
		t.Fatalf("parent registry closed with the child: %v", err)
	}
	if _, err := st.ListCompanies(ctx); err != nil {
		t.Fatalf("parent workspace unusable: %v", err)
	}
}
