package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

// Serper is the discovery provider (Google organic results).
type Serper struct {
	APIKey  string
	BaseURL string
	HTTP    *http.Client
}

// NewSerper builds a client. No key returns a nil Searcher, which the agent
// treats as "discovery not configured" instead of a provider that always fails.
func NewSerper(key string) Searcher {
	key = strings.TrimSpace(key)
	if key == "" {
		return nil
	}
	return &Serper{
		APIKey:  key,
		BaseURL: "https://google.serper.dev",
		HTTP:    &http.Client{Timeout: 20 * time.Second},
	}
}

// Search runs one query and returns organic results.
func (s *Serper) Search(ctx context.Context, query string) ([]SearchResult, error) {
	if s.APIKey == "" {
		return nil, fmt.Errorf("serper: no api key")
	}
	base := s.BaseURL
	if base == "" {
		base = "https://google.serper.dev"
	}
	payload, _ := json.Marshal(map[string]any{"q": query, "num": 10})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(base, "/")+"/search", bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("X-API-KEY", s.APIKey)
	req.Header.Set("Content-Type", "application/json")
	res, err := s.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(res.Body, 4<<20))
	if res.StatusCode >= 300 {
		return nil, fmt.Errorf("serper: %d %s", res.StatusCode, truncate(string(raw), 200))
	}
	var out struct {
		Organic []struct {
			Title   string `json:"title"`
			Link    string `json:"link"`
			Snippet string `json:"snippet"`
		} `json:"organic"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	results := make([]SearchResult, 0, len(out.Organic))
	for _, r := range out.Organic {
		results = append(results, SearchResult{Title: r.Title, Link: r.Link, Snippet: r.Snippet})
	}
	return results, nil
}

// SearchSwitch is a hot-swappable Searcher. Settings can add or replace the
// Serper key while the process runs, so the agent and the assistant hold this
// one value instead of a client captured at boot (same pattern as
// llm.Switch). A nil client means discovery search is not configured.
type SearchSwitch struct {
	mu     sync.RWMutex
	client Searcher
}

// NewSearchSwitch wraps a boot-time client, which may be nil.
func NewSearchSwitch(client Searcher) *SearchSwitch { return &SearchSwitch{client: client} }

// Set replaces the active client. A nil client disables search.
func (s *SearchSwitch) Set(client Searcher) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.client = client
	s.mu.Unlock()
}

func (s *SearchSwitch) current() Searcher {
	if s == nil {
		return nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.client
}

// Available reports whether a search client is installed.
func (s *SearchSwitch) Available() bool { return s.current() != nil }

// Search delegates to the active client.
func (s *SearchSwitch) Search(ctx context.Context, query string) ([]SearchResult, error) {
	c := s.current()
	if c == nil {
		return nil, errors.New("serper: not configured")
	}
	return c.Search(ctx, query)
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
