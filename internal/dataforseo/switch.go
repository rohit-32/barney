package dataforseo

import (
	"context"
	"errors"
	"sync"
)

// ErrNotConfigured is returned by Switch methods when no client is installed.
var ErrNotConfigured = errors.New("dataforseo: not configured")

// Switch is a hot-swappable Client. Settings can add or replace the
// DataForSEO credentials while the process runs, so every consumer holds
// this one value instead of a client captured at boot (same pattern as
// llm.Switch). A nil client means DataForSEO is not configured.
type Switch struct {
	mu     sync.RWMutex
	client *Client
}

// NewSwitch wraps a boot-time client, which may be nil.
func NewSwitch(client *Client) *Switch { return &Switch{client: client} }

// Set replaces the active client. A nil client disables DataForSEO.
func (s *Switch) Set(client *Client) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.client = client
	s.mu.Unlock()
}

func (s *Switch) current() *Client {
	if s == nil {
		return nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.client
}

// Available reports whether a client with credentials is installed.
func (s *Switch) Available() bool { return s.current().Available() }

// OrganicSERP delegates to the active client.
func (s *Switch) OrganicSERP(ctx context.Context, keyword, location, language string) ([]SerpResult, error) {
	c := s.current()
	if c == nil {
		return nil, ErrNotConfigured
	}
	return c.OrganicSERP(ctx, keyword, location, language)
}

// RankedKeywords delegates to the active client.
func (s *Switch) RankedKeywords(ctx context.Context, domain string, limit int) ([]RankedKeyword, error) {
	c := s.current()
	if c == nil {
		return nil, ErrNotConfigured
	}
	return c.RankedKeywords(ctx, domain, limit)
}
