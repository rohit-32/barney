package llm

import (
	"context"
	"encoding/json"
)

// Tool is one callable function advertised to the model.
type Tool struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Schema      json.RawMessage `json:"schema"`
}

// ToolCall is the model's request to run a tool.
type ToolCall struct {
	ID    string          `json:"id"`
	Name  string          `json:"name"`
	Input json.RawMessage `json:"input"`
}

// Message is one item of the conversation.
type Message struct {
	Role       string     `json:"role"` // user | assistant | tool
	Content    string     `json:"content"`
	ToolCalls  []ToolCall `json:"tool_calls,omitempty"`
	ToolCallID string     `json:"tool_call_id,omitempty"`
}

// Turn is one model response: text and/or tool calls.
type Turn struct {
	Text  string     `json:"text"`
	Calls []ToolCall `json:"calls"`
	Model string     `json:"model,omitempty"`
}

// ToolClient is implemented by providers that support function calling. The
// assistant falls back to plain Complete when a client does not.
type ToolClient interface {
	Client
	CompleteTools(ctx context.Context, system string, history []Message, tools []Tool) (Turn, error)
}

// SupportsTools reports whether a client can do function calling.
func SupportsTools(c Client) bool {
	_, ok := c.(ToolClient)
	return ok
}
