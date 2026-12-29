package assistant

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/oc-products/barney/internal/llm"
)

type refreshPromptModel struct {
	systems []string
	turn    int
}

func (m *refreshPromptModel) Complete(context.Context, string, string) (string, error) {
	return "", nil
}
func (m *refreshPromptModel) Name() string { return "refresh-capture" }
func (m *refreshPromptModel) CompleteTools(_ context.Context, system string, _ []llm.Message, _ []llm.Tool) (llm.Turn, error) {
	m.systems = append(m.systems, system)
	m.turn++
	if m.turn == 1 {
		return llm.Turn{Calls: []llm.ToolCall{{
			ID: "1", Name: "set_product", Input: json.RawMessage(`{"text":"refreshed product line"}`),
		}}}, nil
	}
	return llm.Turn{Text: "done"}, nil
}

func TestSystemPromptRefreshesAfterWrite(t *testing.T) {
	ctx := context.Background()
	a, _ := testAssistant(t, nil)
	model := &refreshPromptModel{}
	a.Model = model
	if _, err := a.Ask(ctx, "change the product", "setup"); err != nil {
		t.Fatal(err)
	}
	if len(model.systems) < 2 {
		t.Fatalf("expected at least two hops, got %d", len(model.systems))
	}
	if strings.Contains(model.systems[0], "refreshed product line") {
		t.Fatal("first prompt unexpectedly contained the not-yet-written product")
	}
	if !strings.Contains(model.systems[1], "refreshed product line") {
		t.Fatalf("second prompt did not refresh live state:\n%s", model.systems[1])
	}
}
