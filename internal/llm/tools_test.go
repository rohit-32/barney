package llm

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Two scripted turns: a tool call, then the final answer.
func TestMockScriptsTurns(t *testing.T) {
	m := &Mock{Turns: []Turn{
		{Calls: []ToolCall{{ID: "1", Name: "get_state", Input: json.RawMessage(`{}`)}}},
		{Text: "Here is the ICP."},
	}}
	first, err := m.CompleteTools(context.Background(), "", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(first.Calls) != 1 || first.Calls[0].Name != "get_state" {
		t.Fatalf("first turn should call get_state: %+v", first)
	}
	second, _ := m.CompleteTools(context.Background(), "", nil, nil)
	if second.Text != "Here is the ICP." {
		t.Fatalf("second turn text wrong: %+v", second)
	}
	third, _ := m.CompleteTools(context.Background(), "", nil, nil)
	if len(third.Calls) != 0 || third.Text == "" {
		t.Fatalf("script exhausted should return a terminal turn: %+v", third)
	}
}

func TestSchemaOrEmpty(t *testing.T) {
	if got := string(schemaOrEmpty(nil)); !strings.Contains(got, "object") {
		t.Fatalf("empty schema should default to an object: %s", got)
	}
	raw := json.RawMessage(`{"type":"object","properties":{"q":{"type":"string"}}}`)
	if string(schemaOrEmpty(raw)) != string(raw) {
		t.Fatal("explicit schema must be preserved")
	}
}

func TestAnthropicMessages(t *testing.T) {
	msgs := anthropicMessages([]Message{
		{Role: "user", Content: "change the ICP"},
		{Role: "assistant", ToolCalls: []ToolCall{{ID: "t1", Name: "set_icp", Input: json.RawMessage(`{"industries":["SaaS"]}`)}}},
		{Role: "tool", ToolCallID: "t1", Content: `{"ok":true}`},
	})
	if len(msgs) != 3 {
		t.Fatalf("want 3 messages, got %d", len(msgs))
	}
	if role, _ := msgs[1]["role"].(string); role != "assistant" {
		t.Fatalf("assistant role lost: %+v", msgs[1])
	}
	blocks, ok := msgs[2]["content"].([]map[string]any)
	if !ok || len(blocks) != 1 || blocks[0]["type"] != "tool_result" {
		t.Fatalf("tool result not shaped for anthropic: %+v", msgs[2])
	}
}

func TestAnthropicMessagesGroupsToolResults(t *testing.T) {
	msgs := anthropicMessages([]Message{
		{Role: "user", Content: "change ICP and offers"},
		{Role: "assistant", ToolCalls: []ToolCall{
			{ID: "t1", Name: "set_icp", Input: json.RawMessage(`{"industries":["SaaS"]}`)},
			{ID: "t2", Name: "set_offers", Input: json.RawMessage(`{"offers":[]}`)},
		}},
		{Role: "tool", ToolCallID: "t1", Content: `{"ok":true}`},
		{Role: "tool", ToolCallID: "t2", Content: `{"ok":true}`},
	})
	if len(msgs) != 3 {
		t.Fatalf("want 3 messages (tool results grouped), got %d", len(msgs))
	}
	blocks, ok := msgs[2]["content"].([]map[string]any)
	if !ok || len(blocks) != 2 || blocks[0]["tool_use_id"] != "t1" || blocks[1]["tool_use_id"] != "t2" {
		t.Fatalf("tool results not grouped: %+v", msgs[2])
	}
}

func TestCompleteToolsUsesReasoningBudget(t *testing.T) {
	var captured map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &captured)
		w.Header().Set("content-type", "application/json")
		_, _ = io.WriteString(w, `{"content":[{"type":"text","text":"ok"}]}`)
	}))
	defer srv.Close()
	c := &anthropic{provider: "test", key: "k", model: "m", base: srv.URL, http: srv.Client()}
	turn, err := c.CompleteTools(context.Background(), "sys", []Message{{Role: "user", Content: "hi"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if turn.Text != "ok" {
		t.Fatalf("text = %q", turn.Text)
	}
	if maxTokens, _ := captured["max_tokens"].(float64); maxTokens < 4000 {
		t.Fatalf("max_tokens = %v, want at least 4000", captured["max_tokens"])
	}
}

func TestSupportsTools(t *testing.T) {
	if !SupportsTools(&Mock{}) {
		t.Fatal("mock implements the tool interface")
	}
	var plain Client = plainOnly{}
	if SupportsTools(plain) {
		t.Fatal("a completion-only client must not claim tool support")
	}
}

type plainOnly struct{}

func (plainOnly) Complete(context.Context, string, string) (string, error) { return "", nil }
func (plainOnly) Name() string                                             { return "plain" }
