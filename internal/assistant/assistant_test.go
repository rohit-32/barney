package assistant

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"

	"github.com/oc-products/barney/internal/llm"
	"github.com/oc-products/barney/internal/service"
	"github.com/oc-products/barney/internal/store"
)

func testAssistant(t *testing.T, turns []llm.Turn) (*Agent, *store.Store) {
	t.Helper()
	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i + 11)
	}
	st, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "chat.db"), key, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	model := &llm.Mock{Turns: turns}
	svc := service.New(st, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	return New(st, svc, model, nil, nil, nil, slog.New(slog.NewTextHandler(io.Discard, nil))), st
}

func TestAskRunsToolThenAnswers(t *testing.T) {
	ctx := context.Background()
	a, st := testAssistant(t, []llm.Turn{
		{Calls: []llm.ToolCall{{ID: "1", Name: "get_state", Input: json.RawMessage(`{}`)}}},
		{Text: "Your ICP currently targets SaaS."},
	})

	reply, err := a.Ask(ctx, "what is my ICP?", "setup")
	if err != nil {
		t.Fatal(err)
	}
	if reply.Message.Content != "Your ICP currently targets SaaS." {
		t.Fatalf("unexpected answer: %q", reply.Message.Content)
	}
	if len(reply.ToolRuns) != 1 || reply.ToolRuns[0].Name != "get_state" || !reply.ToolRuns[0].OK {
		t.Fatalf("tool did not run: %+v", reply.ToolRuns)
	}
	thread, err := st.ChatThread(ctx, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(thread) != 2 || thread[0].Role != "user" || thread[1].Role != "assistant" {
		t.Fatalf("thread not persisted: %+v", thread)
	}
}

func TestAskWritesICPWithUndo(t *testing.T) {
	ctx := context.Background()
	a, st := testAssistant(t, []llm.Turn{
		{Calls: []llm.ToolCall{{
			ID:    "1",
			Name:  "set_icp",
			Input: json.RawMessage(`{"industries":["Fintech"],"size":"20-200","titles":["CTO"],"geo":["US"],"triggers":[],"exclude":["agencies"]}`),
		}}},
	})

	reply, err := a.Ask(ctx, "target fintech instead", "setup")
	if err != nil {
		t.Fatal(err)
	}
	icp, _, _, _, _, _ := st.Settings(ctx)
	if len(icp.Industries) != 1 || icp.Industries[0] != "Fintech" {
		t.Fatalf("ICP not written: %+v", icp)
	}
	if len(reply.Undo) != 1 {
		t.Fatalf("write should record an undo snapshot: %+v", reply.Undo)
	}
	// Restoring the snapshot puts the previous ICP back.
	var before store.ICP
	_ = json.Unmarshal([]byte(reply.Undo[0].BeforeJSON), &before)
	if len(before.Industries) != 0 {
		t.Fatalf("snapshot should hold the empty original ICP: %+v", before)
	}
}

func TestAskRejectsUnknownToolAndStops(t *testing.T) {
	ctx := context.Background()
	a, _ := testAssistant(t, []llm.Turn{
		{Calls: []llm.ToolCall{{ID: "1", Name: "send_email", Input: json.RawMessage(`{}`)}}},
		{Text: "I cannot send email."},
	})
	reply, err := a.Ask(ctx, "send it", "outbox")
	if err != nil {
		t.Fatal(err)
	}
	if reply.ToolRuns[0].OK {
		t.Fatal("unknown tool must be reported as failed")
	}
	if len(a.Tools) == 0 {
		t.Fatal("tools should be registered")
	}
	for _, tool := range a.Tools {
		if tool.Name == "send" || tool.Name == "approve" {
			t.Fatalf("assistant must never expose %s", tool.Name)
		}
	}
}

func TestAskWithoutModel(t *testing.T) {
	a := &Agent{}
	if _, err := a.Ask(context.Background(), "hi", "today"); err == nil {
		t.Fatal("no model must be an error")
	}
	if a.Enabled() {
		t.Fatal("Enabled must be false without a model")
	}
}

func TestVisibleTextDropsMarkup(t *testing.T) {
	html := `<html><head><style>body{color:red}</style></head><body><h1>Acme</h1><script>alert(1)</script><p>Built with Lovable</p></body></html>`
	got := visibleText(html)
	if strings.Contains(got, "alert") || strings.Contains(got, "color:red") {
		t.Fatalf("script/style leaked: %s", got)
	}
	if !strings.Contains(got, "Acme") || !strings.Contains(got, "Lovable") {
		t.Fatalf("visible text lost: %s", got)
	}
}
