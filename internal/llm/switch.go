package llm

import (
	"context"
	"errors"
	"sync"
)

// Switch is a hot-swappable client. The dashboard can change the model while
// the process runs, so every consumer holds this one value instead of a client
// captured at boot.
type Switch struct {
	mu     sync.RWMutex
	client Client
}

// NewSwitch wraps a boot-time client, which may be nil.
func NewSwitch(client Client) *Switch { return &Switch{client: client} }

// Set replaces the active client. A nil client disables the model.
func (s *Switch) Set(client Client) {
	s.mu.Lock()
	s.client = client
	s.mu.Unlock()
}

func (s *Switch) current() Client {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.client
}

// Name reports the active model, or "" when no model is configured.
func (s *Switch) Name() string {
	if c := s.current(); c != nil {
		return c.Name()
	}
	return ""
}

// Complete delegates, so a nil model stays an error rather than a panic.
func (s *Switch) Complete(ctx context.Context, system, user string) (string, error) {
	c := s.current()
	if c == nil {
		return "", errors.New("llm: no model configured")
	}
	return c.Complete(ctx, system, user)
}

// CompleteTools delegates when the active model supports tool calling.
func (s *Switch) CompleteTools(ctx context.Context, system string, history []Message, tools []Tool) (Turn, error) {
	c := s.current()
	if c == nil {
		return Turn{}, errors.New("llm: no model configured")
	}
	toolClient, ok := c.(ToolClient)
	if !ok {
		return Turn{}, errors.New("llm: " + c.Name() + " does not support tool calling")
	}
	return toolClient.CompleteTools(ctx, system, history, tools)
}

// Enabled reports whether a model is configured and can call tools, which is
// what the assistant and the chat endpoint require.
func (s *Switch) Enabled() bool {
	c := s.current()
	return c != nil && SupportsTools(c)
}
