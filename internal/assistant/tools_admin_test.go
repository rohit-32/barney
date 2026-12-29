package assistant

import (
	"context"
	"encoding/json"
	"regexp"
	"strings"
	"testing"

	"github.com/oc-products/barney/internal/store"
)

func TestAdminDraftToolsApproveRejectEdit(t *testing.T) {
	ctx := context.Background()
	a, st := testAssistant(t, nil)
	co, _, err := st.UpsertCompany(ctx, "acme.com", "Acme", "profiled")
	if err != nil {
		t.Fatal(err)
	}
	p, _, err := st.UpsertProspect(ctx, store.Prospect{CompanyID: co.ID, Name: "Ada", Email: "ada@acme.com", EmailStatus: "verified", Status: "new"})
	if err != nil {
		t.Fatal(err)
	}
	first, _, err := st.InsertDraft(ctx, store.Draft{ProspectID: p.ID, Step: 1, Subject: "hi", Body: "body", Status: "draft"})
	if err != nil {
		t.Fatal(err)
	}
	second, _, err := st.InsertDraft(ctx, store.Draft{ProspectID: p.ID, Step: 2, Subject: "old", Body: "old body", Status: "draft"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.toolApproveDrafts(ctx, ToolContext{}, json.RawMessage(`{}`)); err == nil {
		t.Fatal("approve without ids/campaign/all must fail")
	}
	if _, err := a.toolApproveDrafts(ctx, ToolContext{}, json.RawMessage(`{"ids":["`+first+`"]}`)); err != nil {
		t.Fatal(err)
	}
	row, err := st.OutboxRow(ctx, first)
	if err != nil || row.Status != "approved" {
		t.Fatalf("draft not approved: %+v err=%v", row, err)
	}
	if _, err := a.toolRejectDrafts(ctx, ToolContext{}, json.RawMessage(`{"ids":["`+first+`"]}`)); err != nil {
		t.Fatal(err)
	}
	row, _ = st.OutboxRow(ctx, first)
	if row.Status != "cancelled" {
		t.Fatalf("draft not rejected: %+v", row)
	}
	if _, err := a.toolEditDraft(ctx, ToolContext{}, json.RawMessage(`{"id":"`+second+`","subject":"new","body":"new body"}`)); err != nil {
		t.Fatal(err)
	}
	row, _ = st.OutboxRow(ctx, second)
	if row.Subject != "new" || row.Body != "new body" {
		t.Fatalf("draft not edited: %+v", row)
	}
}

func TestSetAgentPromptUndoRestoresPreviousText(t *testing.T) {
	ctx := context.Background()
	a, st := testAssistant(t, nil)
	first, err := a.toolSetAgentPrompt(ctx, ToolContext{MessageID: "m1"}, json.RawMessage(`{"text":"Custom rules."}`))
	if err != nil {
		t.Fatal(err)
	}
	if first.UndoID == "" {
		t.Fatal("missing undo id")
	}
	second, err := a.toolSetAgentPrompt(ctx, ToolContext{MessageID: "m2"}, json.RawMessage(`{"text":"Second rules."}`))
	if err != nil {
		t.Fatal(err)
	}
	undo, err := st.UndoByID(ctx, second.UndoID)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Svc.RestoreSetting(ctx, undo.Key, undo.BeforeJSON); err != nil {
		t.Fatal(err)
	}
	var got string
	if err := st.GetSetting(ctx, AgentPromptKey, &got); err != nil || got != "Custom rules." {
		t.Fatalf("restored prompt = %q err=%v", got, err)
	}
}

func TestAdminToolsStayInsideConstraints(t *testing.T) {
	a, _ := testAssistant(t, nil)
	forbidden := regexp.MustCompile(`(?i)(delete_project|create_project|new_project|sql|database|secret|api_key|apikey|password|credential|set_model|list_models|integration)`)
	seen := map[string]bool{}
	for _, tool := range a.Tools {
		seen[tool.Name] = true
		if forbidden.MatchString(tool.Name) {
			t.Fatalf("tool %q violates constraints", tool.Name)
		}
	}
	for _, want := range []string{
		"analyse_site", "ranked_keywords", "enrich_company", "verify_email",
		"approve_drafts", "reject_drafts", "edit_draft", "set_paused",
		"list_projects", "switch_project", "test_mailbox", "restore_backup",
	} {
		if !seen[want] {
			t.Fatalf("missing admin/data-source tool %q", want)
		}
	}
	for _, tool := range a.Tools {
		if strings.Contains(string(tool.Schema), `"password"`) || strings.Contains(string(tool.Schema), `"api_key"`) {
			t.Fatalf("tool %q schema asks for a secret", tool.Name)
		}
	}
}
