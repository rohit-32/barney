package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
)

// CompleteTools sends the conversation with tool definitions (Anthropic).
func (a *anthropic) CompleteTools(ctx context.Context, system string, history []Message, tools []Tool) (Turn, error) {
	body := map[string]any{
		"model":      a.model,
		"max_tokens": 4000,
		"system":     system,
		"messages":   anthropicMessages(history),
	}
	if len(tools) > 0 {
		defs := make([]map[string]any, 0, len(tools))
		for _, t := range tools {
			defs = append(defs, map[string]any{
				"name":         t.Name,
				"description":  t.Description,
				"input_schema": schemaOrEmpty(t.Schema),
			})
		}
		body["tools"] = defs
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return Turn{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.endpoint(), bytes.NewReader(raw))
	if err != nil {
		return Turn{}, err
	}
	req.Header.Set("content-type", "application/json")
	req.Header.Set("x-api-key", a.key)
	req.Header.Set("anthropic-version", a.version())
	res, err := a.http.Do(req)
	if err != nil {
		return Turn{}, err
	}
	defer res.Body.Close()
	payload, _ := io.ReadAll(io.LimitReader(res.Body, 8<<20))
	if res.StatusCode >= 300 {
		return Turn{}, fmt.Errorf("%s: %d %s", a.label(), res.StatusCode, truncate(string(payload), 400))
	}
	var out struct {
		Content []struct {
			Type  string          `json:"type"`
			Text  string          `json:"text"`
			ID    string          `json:"id"`
			Name  string          `json:"name"`
			Input json.RawMessage `json:"input"`
		} `json:"content"`
	}
	if err := json.Unmarshal(payload, &out); err != nil {
		return Turn{}, err
	}
	turn := Turn{Model: a.model}
	for _, block := range out.Content {
		switch block.Type {
		case "text":
			turn.Text += block.Text
		case "tool_use":
			turn.Calls = append(turn.Calls, ToolCall{ID: block.ID, Name: block.Name, Input: block.Input})
		}
	}
	return turn, nil
}

func anthropicMessages(history []Message) []map[string]any {
	out := make([]map[string]any, 0, len(history))
	for i := 0; i < len(history); i++ {
		m := history[i]
		switch m.Role {
		case "tool":
			// Anthropic requires every tool_result answering one assistant
			// tool_use turn inside a single user message.
			blocks := []map[string]any{}
			for i < len(history) && history[i].Role == "tool" {
				blocks = append(blocks, map[string]any{
					"type":        "tool_result",
					"tool_use_id": history[i].ToolCallID,
					"content":     history[i].Content,
				})
				i++
			}
			i--
			out = append(out, map[string]any{"role": "user", "content": blocks})
		case "assistant":
			if len(m.ToolCalls) > 0 {
				blocks := make([]map[string]any, 0, len(m.ToolCalls)+1)
				if m.Content != "" {
					blocks = append(blocks, map[string]any{"type": "text", "text": m.Content})
				}
				for _, c := range m.ToolCalls {
					blocks = append(blocks, map[string]any{
						"type": "tool_use", "id": c.ID, "name": c.Name, "input": schemaOrEmpty(c.Input),
					})
				}
				out = append(out, map[string]any{"role": "assistant", "content": blocks})
				continue
			}
			out = append(out, map[string]any{"role": "assistant", "content": m.Content})
		default:
			out = append(out, map[string]any{"role": "user", "content": m.Content})
		}
	}
	return out
}

// CompleteTools sends the conversation with tool definitions (OpenAI).
func (o *openai) CompleteTools(ctx context.Context, system string, history []Message, tools []Tool) (Turn, error) {
	msgs := []map[string]any{{"role": "system", "content": system}}
	for _, m := range history {
		switch m.Role {
		case "tool":
			msgs = append(msgs, map[string]any{"role": "tool", "tool_call_id": m.ToolCallID, "content": m.Content})
		case "assistant":
			entry := map[string]any{"role": "assistant", "content": m.Content}
			if len(m.ToolCalls) > 0 {
				calls := make([]map[string]any, 0, len(m.ToolCalls))
				for _, c := range m.ToolCalls {
					calls = append(calls, map[string]any{
						"id":   c.ID,
						"type": "function",
						"function": map[string]any{
							"name":      c.Name,
							"arguments": string(schemaOrEmpty(c.Input)),
						},
					})
				}
				entry["tool_calls"] = calls
			}
			msgs = append(msgs, entry)
		default:
			msgs = append(msgs, map[string]any{"role": "user", "content": m.Content})
		}
	}
	body := map[string]any{"model": o.model, "messages": msgs, "temperature": 0.3}
	if len(tools) > 0 {
		defs := make([]map[string]any, 0, len(tools))
		for _, t := range tools {
			defs = append(defs, map[string]any{
				"type": "function",
				"function": map[string]any{
					"name":        t.Name,
					"description": t.Description,
					"parameters":  schemaOrEmpty(t.Schema),
				},
			})
		}
		body["tools"] = defs
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return Turn{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, o.base+"/chat/completions", bytes.NewReader(raw))
	if err != nil {
		return Turn{}, err
	}
	req.Header.Set("content-type", "application/json")
	req.Header.Set("authorization", "Bearer "+o.key)
	res, err := o.http.Do(req)
	if err != nil {
		return Turn{}, err
	}
	defer res.Body.Close()
	payload, _ := io.ReadAll(io.LimitReader(res.Body, 8<<20))
	if res.StatusCode >= 300 {
		return Turn{}, fmt.Errorf("%s: %d %s", o.provider, res.StatusCode, truncate(string(payload), 400))
	}
	var out struct {
		Choices []struct {
			Message struct {
				Content   string `json:"content"`
				ToolCalls []struct {
					ID       string `json:"id"`
					Function struct {
						Name      string `json:"name"`
						Arguments string `json:"arguments"`
					} `json:"function"`
				} `json:"tool_calls"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(payload, &out); err != nil {
		return Turn{}, err
	}
	if len(out.Choices) == 0 {
		return Turn{}, fmt.Errorf("%s: empty completion", o.provider)
	}
	turn := Turn{Text: out.Choices[0].Message.Content, Model: o.model}
	for _, c := range out.Choices[0].Message.ToolCalls {
		turn.Calls = append(turn.Calls, ToolCall{
			ID: c.ID, Name: c.Function.Name, Input: json.RawMessage(c.Function.Arguments),
		})
	}
	return turn, nil
}

// schemaOrEmpty keeps an absent schema valid for both providers.
func schemaOrEmpty(raw json.RawMessage) json.RawMessage {
	if len(bytes.TrimSpace(raw)) == 0 {
		return json.RawMessage(`{"type":"object","properties":{}}`)
	}
	return raw
}
