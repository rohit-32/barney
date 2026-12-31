package enrich

import (
	"context"
	"errors"
	"sync"
)

// ErrNotConfigured is returned by Switch methods when no client is installed.
var ErrNotConfigured = errors.New("enrich: not configured")

// Switch is a hot-swappable Client. Settings can add or replace the Enrich
// key while the process runs, so every consumer holds this one value instead
// of a client captured at boot (same pattern as llm.Switch). A nil client
// means Enrich is not configured.
type Switch struct {
	mu     sync.RWMutex
	client *Client
}

// NewSwitch wraps a boot-time client, which may be nil.
func NewSwitch(client *Client) *Switch { return &Switch{client: client} }

// Set replaces the active client. A nil client disables Enrich.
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

// Available reports whether a client with a key is installed.
func (s *Switch) Available() bool { return s.current().Available() }

// DomainSearch delegates to the active client.
func (s *Switch) DomainSearch(ctx context.Context, domains []string, limitPerDomain int) ([]Person, error) {
	c := s.current()
	if c == nil {
		return nil, ErrNotConfigured
	}
	return c.DomainSearch(ctx, domains, limitPerDomain)
}

// DomainSearchNoEmail delegates without buying email addresses.
func (s *Switch) DomainSearchNoEmail(ctx context.Context, domains []string, limitPerDomain int) ([]Person, error) {
	c := s.current()
	if c == nil {
		return nil, ErrNotConfigured
	}
	return c.DomainSearchNoEmail(ctx, domains, limitPerDomain)
}

// SearchLeads delegates to the active client's title-filtered lead search.
func (s *Switch) SearchLeads(ctx context.Context, q LeadSearchQuery) ([]LeadFinderLead, bool, error) {
	c := s.current()
	if c == nil {
		return nil, false, ErrNotConfigured
	}
	return c.SearchLeads(ctx, q)
}

// RevealEmails delegates to the active client's reveal path.
func (s *Switch) RevealEmails(ctx context.Context, leadIDs []string) (map[string]string, error) {
	c := s.current()
	if c == nil {
		return nil, ErrNotConfigured
	}
	return c.RevealEmails(ctx, leadIDs)
}

// FindEmail delegates to the active client's Email Finder.
func (s *Switch) FindEmail(ctx context.Context, firstName, lastName, domainName string) (string, bool, error) {
	c := s.current()
	if c == nil {
		return "", false, ErrNotConfigured
	}
	return c.FindEmail(ctx, firstName, lastName, domainName)
}

// Validate delegates to the active client.
func (s *Switch) Validate(ctx context.Context, email string) (Validation, error) {
	c := s.current()
	if c == nil {
		return Validation{}, ErrNotConfigured
	}
	return c.Validate(ctx, email)
}

// ReverseLookup delegates to the active client.
func (s *Switch) ReverseLookup(ctx context.Context, email string) (Person, error) {
	c := s.current()
	if c == nil {
		return Person{}, ErrNotConfigured
	}
	return c.ReverseLookup(ctx, email)
}

// ResetSpend clears the active client's per-run credit counter.
func (s *Switch) ResetSpend() {
	if c := s.current(); c != nil {
		c.ResetSpend()
	}
}

// Balance delegates to the active client.
func (s *Switch) Balance(ctx context.Context) (float64, error) {
	c := s.current()
	if c == nil {
		return 0, ErrNotConfigured
	}
	return c.Balance(ctx)
}
