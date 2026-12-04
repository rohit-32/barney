// Package llm is a tiny provider-agnostic text completion client. Anthropic,
// OpenAI-compatible endpoints and a deterministic mock share one interface;
// the writer falls back to templates when no client is configured.
package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// Client is the only thing the agent knows about a model.
type Client interface {
	Complete(ctx context.Context, system, user string) (string, error)
	Name() string
}

// New builds a client from a provider name and key. An empty key returns nil,
// which callers treat as "use the deterministic fallback".
func New(provider, apiKey, model, baseURL string, httpClient *http.Client) Client {
	key := strings.TrimSpace(apiKey)
	if key == "" {
		return nil
	}
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 90 * time.Second}
	}
	switch strings.ToLower(strings.TrimSpace(provider)) {
	case "anthropic":
		if model == "" {
			model = "claude-sonnet-4-20250514"
		}
		return &anthropic{key: key, model: model, http: httpClient}
	case "openai":
		if model == "" {
			model = "gpt-4o-mini"
		}
		if baseURL == "" {
			baseURL = "https://api.openai.com/v1"
		}
		return &openai{provider: "openai", key: key, model: model, base: strings.TrimRight(baseURL, "/"), http: httpClient}
	case "commandcode":
		if model == "" {
			model = "command-code"
		}
		if baseURL == "" {
			baseURL = "https://api.commandcode.ai/v1"
		}
		return &openai{provider: "commandcode", key: key, model: model, base: strings.TrimRight(baseURL, "/"), http: httpClient}
	default:
		return nil
	}
}

type anthropic struct {
	key   string
	model string
	http  *http.Client
}

func (a *anthropic) Name() string { return "anthropic:" + a.model }

func (a *anthropic) Complete(ctx context.Context, system, user string) (string, error) {
	body := map[string]any{
		"model":      a.model,
		"max_tokens": 1500,
		"system":     system,
		"messages":   []map[string]string{{"role": "user", "content": user}},
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://api.anthropic.com/v1/messages", bytes.NewReader(raw))
	if err != nil {
		return "", err
	}
	req.Header.Set("content-type", "application/json")
	req.Header.Set("x-api-key", a.key)
	req.Header.Set("anthropic-version", "2023-06-01")
	res, err := a.http.Do(req)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	payload, _ := io.ReadAll(io.LimitReader(res.Body, 4<<20))
	if res.StatusCode >= 300 {
		return "", fmt.Errorf("anthropic: %d %s", res.StatusCode, truncate(string(payload), 300))
	}
	var out struct {
		Content []struct {
			Text string `json:"text"`
		} `json:"content"`
	}
	if err := json.Unmarshal(payload, &out); err != nil {
		return "", err
	}
	if len(out.Content) == 0 {
		return "", errors.New("anthropic: empty completion")
	}
	return out.Content[0].Text, nil
}

type openai struct {
	provider string
	key      string
	model    string
	base     string
	http     *http.Client
}

func (o *openai) Name() string { return o.provider + ":" + o.model }

func (o *openai) Complete(ctx context.Context, system, user string) (string, error) {
	body := map[string]any{
		"model": o.model,
		"messages": []map[string]string{
			{"role": "system", "content": system},
			{"role": "user", "content": user},
		},
		"temperature": 0.4,
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, o.base+"/chat/completions", bytes.NewReader(raw))
	if err != nil {
		return "", err
	}
	req.Header.Set("content-type", "application/json")
	req.Header.Set("authorization", "Bearer "+o.key)
	res, err := o.http.Do(req)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	payload, _ := io.ReadAll(io.LimitReader(res.Body, 4<<20))
	if res.StatusCode >= 300 {
		return "", fmt.Errorf("openai: %d %s", res.StatusCode, truncate(string(payload), 300))
	}
	var out struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(payload, &out); err != nil {
		return "", err
	}
	if len(out.Choices) == 0 {
		return "", errors.New("openai: empty completion")
	}
	return out.Choices[0].Message.Content, nil
}

// Mock returns a fixed string and records prompts; tests use it to prove the
// writer asks for exactly one hook.
type Mock struct {
	Response string
	Err      error
	Calls    []string

	// Turns is consumed in order by CompleteTools so the assistant loop can be
	// tested without a network. When empty, Turn is returned every time.
	Turns []Turn
	Turn  Turn
	turn  int
}

func (m *Mock) Name() string { return "mock" }

func (m *Mock) Complete(_ context.Context, _, user string) (string, error) {
	m.Calls = append(m.Calls, user)
	return m.Response, m.Err
}

// CompleteTools replays scripted turns; a call beyond the script returns the
// last turn with no tool calls so the loop always terminates.
func (m *Mock) CompleteTools(_ context.Context, _ string, _ []Message, _ []Tool) (Turn, error) {
	if m.Err != nil {
		return Turn{}, m.Err
	}
	if len(m.Turns) == 0 {
		return m.Turn, nil
	}
	if m.turn >= len(m.Turns) {
		return Turn{Text: "done"}, nil
	}
	t := m.Turns[m.turn]
	m.turn++
	return t, nil
}

// JSON extracts the first balanced JSON object or array from a model reply,
// tolerating markdown fences and prose around it.
func JSON(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.Index(s, "```"); i >= 0 {
		rest := s[i+3:]
		if j := strings.IndexByte(rest, '\n'); j >= 0 {
			rest = rest[j+1:]
		}
		if k := strings.Index(rest, "```"); k >= 0 {
			s = strings.TrimSpace(rest[:k])
		}
	}
	for _, pair := range [][2]byte{{'{', '}'}, {'[', ']'}} {
		start := strings.IndexByte(s, pair[0])
		if start < 0 {
			continue
		}
		depth := 0
		inString := false
		escaped := false
		for i := start; i < len(s); i++ {
			c := s[i]
			if inString {
				if escaped {
					escaped = false
				} else if c == '\\' {
					escaped = true
				} else if c == '"' {
					inString = false
				}
				continue
			}
			if c == '"' {
				inString = true
				continue
			}
			if c == pair[0] {
				depth++
			} else if c == pair[1] {
				depth--
				if depth == 0 {
					return s[start : i+1]
				}
			}
		}
	}
	return s
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
