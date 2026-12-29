package store

import (
	"context"
	"database/sql"
	"errors"
	"testing"
)

func TestDeleteCompanyCascades(t *testing.T) {
	ctx := context.Background()
	st := testStore(t)
	bad, _, err := st.UpsertCompany(ctx, "clutch.co", "Top Software Development Companies", "profiled")
	if err != nil {
		t.Fatal(err)
	}
	keep, _, err := st.UpsertCompany(ctx, "acme.com", "Acme", "profiled")
	if err != nil {
		t.Fatal(err)
	}
	badProspect, _, err := st.UpsertProspect(ctx, Prospect{CompanyID: bad.ID, Name: "Bad", Email: "bad@clutch.co", EmailStatus: "verified", Status: "verified"})
	if err != nil {
		t.Fatal(err)
	}
	keepProspect, _, err := st.UpsertProspect(ctx, Prospect{CompanyID: keep.ID, Name: "Ada", Email: "ada@acme.com", EmailStatus: "verified", Status: "verified"})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.InsertDraft(ctx, Draft{ProspectID: badProspect.ID, Step: 1, Subject: "s", Body: "b"}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.InsertDraft(ctx, Draft{ProspectID: keepProspect.ID, Step: 1, Subject: "s", Body: "b"}); err != nil {
		t.Fatal(err)
	}
	if err := st.AddObservation(ctx, bad.ID, "TECH_STACK", "WordPress", "html", 0.8); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB.ExecContext(ctx, `INSERT INTO conversations(id, prospect_id, company_id, created_at, updated_at) VALUES('cv1',?,?,'2026-01-01','2026-01-01')`, badProspect.ID, bad.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB.ExecContext(ctx, `INSERT INTO inbound_messages(id, prospect_id, company_id, from_addr, internet_message_id, received_at) VALUES('in1',?,?,'x@clutch.co','<m1>','2026-01-01')`, badProspect.ID, bad.ID); err != nil {
		t.Fatal(err)
	}

	if err := st.DeleteCompany(ctx, bad.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := st.CompanyByID(ctx, bad.ID); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("deleted company still readable: %v", err)
	}
	if _, err := st.CompanyByID(ctx, keep.ID); err != nil {
		t.Fatalf("other company removed: %v", err)
	}
	for _, table := range []string{"observations", "prospects", "conversations", "inbound_messages"} {
		var n int
		if err := st.DB.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+table+" WHERE company_id = ?", bad.ID).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n != 0 {
			t.Fatalf("%s still has %d rows for deleted company", table, n)
		}
	}
	var orphanDrafts int
	if err := st.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM outbox WHERE prospect_id = ?`, badProspect.ID).Scan(&orphanDrafts); err != nil {
		t.Fatal(err)
	}
	if orphanDrafts != 0 {
		t.Fatalf("deleted company left %d drafts", orphanDrafts)
	}
	var keepDrafts int
	if err := st.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM outbox WHERE prospect_id = ?`, keepProspect.ID).Scan(&keepDrafts); err != nil {
		t.Fatal(err)
	}
	if keepDrafts != 1 {
		t.Fatalf("other company drafts = %d, want 1", keepDrafts)
	}
	if err := st.DeleteCompany(ctx, bad.ID); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("second delete = %v, want sql.ErrNoRows", err)
	}
}
