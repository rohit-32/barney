// Package dataforseo is a small typed client for the DataForSEO endpoints the
// engine uses: live Google organic SERPs and Labs ranked keywords.
package dataforseo

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

// BudgetError stops a run before it spends past the configured cost.
var BudgetError = errors.New("dataforseo: cost budget reached")

// Client talks to the DataForSEO API.
type Client struct {
	BaseURL  string
	Login    string
	Password string
	HTTP     *http.Client
	MaxCost  float64

	mu   sync.Mutex
	cost float64
}

// New builds a client; a missing login or password returns nil so callers can
// treat the provider as unconfigured.
func New(login, password string, maxCost float64) *Client {
	login = strings.TrimSpace(login)
	password = strings.TrimSpace(password)
	if login == "" || password == "" {
		return nil
	}
	return &Client{
		BaseURL:  "https://api.dataforseo.com",
		Login:    login,
		Password: password,
		HTTP:     &http.Client{Timeout: 45 * time.Second},
		MaxCost:  maxCost,
	}
}

// Spent returns the accumulated cost of this run.
func (c *Client) Spent() float64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cost
}

// Available reports whether the client is configured.
func (c *Client) Available() bool { return c != nil && c.Login != "" }

type envelope struct {
	StatusCode int    `json:"status_code"`
	StatusMsg  string `json:"status_message"`
	Tasks      []struct {
		StatusCode int               `json:"status_code"`
		StatusMsg  string            `json:"status_message"`
		Cost       float64           `json:"cost"`
		Result     []json.RawMessage `json:"result"`
	} `json:"tasks"`
}

func (c *Client) call(ctx context.Context, path string, body any) (envelope, error) {
	raw, err := json.Marshal(body)
	if err != nil {
		return envelope{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(c.BaseURL, "/")+path, bytes.NewReader(raw))
	if err != nil {
		return envelope{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte(c.Login+":"+c.Password)))
	res, err := c.HTTP.Do(req)
	if err != nil {
		return envelope{}, err
	}
	defer res.Body.Close()
	payload, _ := io.ReadAll(io.LimitReader(res.Body, 8<<20))
	if res.StatusCode >= 400 {
		return envelope{}, errors.New("dataforseo: " + strings.TrimSpace(string(payload)))
	}
	var env envelope
	if err := json.Unmarshal(payload, &env); err != nil {
		return env, err
	}
	var spent float64
	for _, task := range env.Tasks {
		spent += task.Cost
	}
	c.mu.Lock()
	c.cost += spent
	over := c.MaxCost > 0 && c.cost > c.MaxCost
	c.mu.Unlock()
	if over {
		return env, BudgetError
	}
	if env.StatusCode >= 40000 {
		return env, errors.New("dataforseo: " + env.StatusMsg)
	}
	return env, nil
}

// SerpResult is one organic result.
type SerpResult struct {
	Title string
	URL   string
	Rank  int
}

// OrganicSERP returns the live Google organic results for a keyword.
func (c *Client) OrganicSERP(ctx context.Context, keyword, location, language string) ([]SerpResult, error) {
	if !c.Available() {
		return nil, errors.New("dataforseo: not configured")
	}
	if location == "" {
		location = "United States"
	}
	if language == "" {
		language = "en"
	}
	env, err := c.call(ctx, "/v3/serp/google/organic/live/advanced", []map[string]any{{
		"keyword": keyword, "location_name": location, "language_code": language, "depth": 20,
	}})
	if err != nil {
		return nil, err
	}
	var out []SerpResult
	for _, raw := range env.Tasks {
		for _, result := range raw.Result {
			var block struct {
				Items []struct {
					Type    string `json:"type"`
					RankAbs int    `json:"rank_absolute"`
					Title   string `json:"title"`
					URL     string `json:"url"`
				} `json:"items"`
			}
			if json.Unmarshal(result, &block) != nil {
				continue
			}
			for _, item := range block.Items {
				if item.Type != "organic" || item.URL == "" {
					continue
				}
				out = append(out, SerpResult{Title: item.Title, URL: item.URL, Rank: item.RankAbs})
			}
		}
	}
	return out, nil
}

// RankedKeyword is one keyword a domain ranks for.
type RankedKeyword struct {
	Keyword  string
	Rank     int
	Volume   int
	Position int
}

// RankedKeywords returns a domain's ranked keywords, best position first.
func (c *Client) RankedKeywords(ctx context.Context, domain string, limit int) ([]RankedKeyword, error) {
	if !c.Available() {
		return nil, errors.New("dataforseo: not configured")
	}
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	env, err := c.call(ctx, "/v3/dataforseo_labs/google/ranked_keywords/live", []map[string]any{{
		"target": domain, "location_name": "United States", "language_code": "en", "limit": limit,
	}})
	if err != nil {
		return nil, err
	}
	var out []RankedKeyword
	for _, task := range env.Tasks {
		for _, result := range task.Result {
			var block struct {
				Items []struct {
					RankedSerpElement struct {
						RankAbsolute int `json:"rank_absolute"`
					} `json:"ranked_serp_element"`
					KeywordData struct {
						Keyword      string `json:"keyword"`
						SearchVolume int    `json:"search_volume"`
					} `json:"keyword_data"`
				} `json:"items"`
			}
			if json.Unmarshal(result, &block) != nil {
				continue
			}
			for _, item := range block.Items {
				if item.KeywordData.Keyword == "" {
					continue
				}
				out = append(out, RankedKeyword{
					Keyword:  item.KeywordData.Keyword,
					Volume:   item.KeywordData.SearchVolume,
					Position: item.RankedSerpElement.RankAbsolute,
				})
			}
		}
	}
	return out, nil
}
