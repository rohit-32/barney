package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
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

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
