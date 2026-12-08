// Package enrich is the typed Enrich.so client. Enrich is the only people and
// verification provider in v1.
package enrich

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

// CreditCapError stops a run before it spends past the configured budget.
var CreditCapError = errors.New("enrich: credit cap reached")

// InsufficientCreditsError is the fatal 402 from the provider.
type InsufficientCreditsError struct {
	Message string
	Credits float64
}

func (e *InsufficientCreditsError) Error() string {
	if e.Message != "" {
		return "enrich: insufficient credits: " + e.Message
	}
	return "enrich: insufficient credits"
}

// Person is one contact returned by a domain search.
type Person struct {
	Name     string
	Title    string
	Email    string
	LinkedIn string
	Domain   string
}

// Validation is an email-verification result.
type Validation struct {
	Result     string
	Status     string
	Confidence float64
}

// Client talks to the Enrich v3 API.
type Client struct {
	BaseURL      string
	APIKey       string
	HTTP         *http.Client
	PollInterval time.Duration
	MaxCredits   float64 // per run; zero disables the cap (never do that in prod)

	spent float64
}

// New builds a client with sane defaults.
// DefaultBaseURL is the host the documented /api/v3 surface answers on.
// api.enrich.so serves a different, JWT-only API (its own /v1/api/*), so the
// same key 404s there.
const DefaultBaseURL = "https://dev.enrich.so"

func New(baseURL, apiKey string, maxCredits int) *Client {
	if baseURL == "" {
		baseURL = DefaultBaseURL
	}
	return &Client{
		BaseURL:      strings.TrimRight(baseURL, "/"),
		APIKey:       apiKey,
		HTTP:         &http.Client{Timeout: 30 * time.Second},
		PollInterval: 5 * time.Second,
		MaxCredits:   float64(maxCredits),
	}
}

// Spent returns the credits observed in this run.
func (c *Client) Spent() float64 { return c.spent }

// Available reports whether a configured key exists.
func (c *Client) Available() bool { return c != nil && c.APIKey != "" }

type envelope struct {
	Success bool            `json:"success"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data"`
	Meta    json.RawMessage `json:"meta"`
}

func (c *Client) post(ctx context.Context, path string, body any) (envelope, error) {
	return c.do(ctx, http.MethodPost, path, body)
}

func (c *Client) get(ctx context.Context, path string) (envelope, error) {
	return c.do(ctx, http.MethodGet, path, nil)
}

func (c *Client) do(ctx context.Context, method, path string, body any) (envelope, error) {
	var rdr io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return envelope{}, err
		}
		rdr = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.BaseURL+path, rdr)
	if err != nil {
		return envelope{}, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Accept", "application/json")
	// x-api-key is the documented header for /api/v3; Bearer also works.
	req.Header.Set("x-api-key", c.APIKey)
	res, err := c.HTTP.Do(req)
	if err != nil {
		return envelope{}, err
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, 8<<20))
	if err != nil {
		return envelope{}, err
	}
	var env envelope
	_ = json.Unmarshal(raw, &env)
	credits := creditsFromMeta(env.Meta)
	if res.StatusCode == http.StatusPaymentRequired {
		return env, &InsufficientCreditsError{Message: firstNonEmpty(env.Message, string(raw)), Credits: credits}
	}
	if res.StatusCode >= 400 {
		return env, fmt.Errorf("enrich: %s %s: %d %s", method, path, res.StatusCode, truncate(string(raw), 300))
	}
	c.spent += credits
	if c.MaxCredits > 0 && c.spent > c.MaxCredits {
		return env, CreditCapError
	}
	return env, nil
}

// creditsFromMeta sums spend counters in meta. Balance keys are ignored; the
// envelope reports both and only spend belongs to a run.
func creditsFromMeta(raw json.RawMessage) float64 {
	if len(raw) == 0 {
		return 0
	}
	var meta map[string]any
	if err := json.Unmarshal(raw, &meta); err != nil {
		return 0
	}
	total := 0.0
	for k, v := range meta {
		key := strings.ToLower(k)
		if !strings.Contains(key, "credit") && !strings.Contains(key, "charge") {
			continue
		}
		if strings.Contains(key, "remain") || strings.Contains(key, "balance") {
			continue
		}
		switch n := v.(type) {
		case float64:
			total += n
		case string:
			var f float64
			if _, err := fmt.Sscanf(n, "%f", &f); err == nil {
				total += f
			}
		}
	}
	return total
}

// DomainSearch starts a batch, polls until complete and returns every page.
// One credit cap governs the whole call.
func (c *Client) DomainSearch(ctx context.Context, domains []string, limitPerDomain int) ([]Person, error) {
	if !c.Available() {
		return nil, errors.New("enrich: no api key")
	}
	if limitPerDomain <= 0 {
		limitPerDomain = 5
	}
	env, err := c.post(ctx, "/api/v3/domain-search/batch", map[string]any{
		"domains": domains, "limitPerDomain": limitPerDomain, "includeEmail": true,
	})
	if err != nil {
		return nil, err
	}
	batchID := firstString(env.Data, "batchId", "batch_id", "id")
	if batchID == "" {
		return nil, errors.New("enrich: batch id missing")
	}
	if err := c.wait(ctx, batchID); err != nil {
		return nil, err
	}
	all := []Person{}
	for page := 1; page <= 100; page++ {
		env, err := c.get(ctx, fmt.Sprintf("/api/v3/domain-search/batch/%s/results?page=%d&limit=100", batchID, page))
		if err != nil {
			return all, err
		}
		people := peopleFromData(env.Data)
		all = append(all, people...)
		if len(people) < 100 {
			break
		}
	}
	return all, nil
}

func (c *Client) wait(ctx context.Context, batchID string) error {
	interval := c.PollInterval
	if interval <= 0 {
		interval = 5 * time.Second
	}
	for attempt := 0; attempt < 120; attempt++ {
		env, err := c.get(ctx, "/api/v3/domain-search/batch/"+batchID)
		if err != nil {
			return err
		}
		status := strings.ToLower(firstString(env.Data, "status", "state"))
		if status == "completed" || status == "complete" || status == "done" || status == "finished" || status == "" {
			return nil
		}
		if status == "failed" || status == "error" {
			return fmt.Errorf("enrich: batch %s: %s", batchID, firstNonEmpty(firstString(env.Data, "error", "message"), status))
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(interval):
		}
	}
	return errors.New("enrich: batch timed out")
}

// Validate checks one address.
func (c *Client) Validate(ctx context.Context, email string) (Validation, error) {
	env, err := c.post(ctx, "/api/v3/email-validation", map[string]any{"email": email})
	if err != nil {
		return Validation{}, err
	}
	var v Validation
	v.Result = firstString(env.Data, "result", "status", "state")
	v.Status = firstString(env.Data, "status", "result")
	v.Confidence = firstFloat(env.Data, "confidence", "score")
	return v, nil
}

// ReverseLookup returns a profile for an address (title, name, links).
func (c *Client) ReverseLookup(ctx context.Context, email string) (Person, error) {
	env, err := c.post(ctx, "/api/v3/reverse-lookup/lookup", map[string]any{"email": email})
	if err != nil {
		return Person{}, err
	}
	people := peopleFromData(env.Data)
	if len(people) > 0 {
		return people[0], nil
	}
	var p Person
	p.Email = firstString(env.Data, "email")
	p.Name = firstString(env.Data, "name", "full_name")
	p.Title = firstString(env.Data, "title", "job_title")
	p.LinkedIn = firstString(env.Data, "linkedin_url", "linkedin")
	return p, nil
}

// Balance reads remaining wallet credits.
// Balance reads the account's remaining credits from the wallet endpoint.
func (c *Client) Balance(ctx context.Context) (float64, error) {
	env, err := c.get(ctx, "/api/v3/wallets/balance")
	if err != nil {
		return 0, err
	}
	if b := firstFloat(env.Data, "balance", "credits", "remaining"); b != 0 {
		return b, nil
	}
	var n float64
	if err := json.Unmarshal(env.Data, &n); err == nil {
		return n, nil
	}
	return 0, nil
}

// VerifyStatus maps a provider verdict to our email/prospect status pair.
func VerifyStatus(result, status string) (emailStatus, prospectStatus string) {
	v := strings.ToLower(strings.TrimSpace(result + " " + status))
	switch {
	case strings.Contains(v, "invalid"), strings.Contains(v, "undeliverable"), strings.Contains(v, "bounced"), strings.Contains(v, "do_not"):
		return "invalid", "invalid"
	case strings.Contains(v, "valid"), strings.Contains(v, "deliverable"), strings.Contains(v, "verified"):
		return "verified", "verified"
	case strings.Contains(v, "risky"), strings.Contains(v, "catch"), strings.Contains(v, "accept_all"), strings.Contains(v, "unverified"):
		return "risky", "risky"
	default:
		return "unknown", "new"
	}
}

// ------------------------------------------------------------- json helpers

func peopleFromData(raw json.RawMessage) []Person {
	if len(raw) == 0 {
		return nil
	}
	var holder any
	if err := json.Unmarshal(raw, &holder); err != nil {
		return nil
	}
	rows := findRowArray(holder)
	out := make([]Person, 0, len(rows))
	for _, row := range rows {
		m, ok := row.(map[string]any)
		if !ok {
			continue
		}
		p := Person{
			Name:     firstAny(m, "name", "full_name", "fullName"),
			Title:    firstAny(m, "title", "job_title", "jobTitle", "position", "headline"),
			Email:    firstAny(m, "email", "work_email", "workEmail", "email_address", "emailAddress"),
			LinkedIn: firstAny(m, "linkedin_url", "linkedinUrl", "linkedin"),
			Domain:   firstAny(m, "domain", "company_domain", "companyDomain", "company_website"),
		}
		if p.Name == "" {
			first := firstAny(m, "first_name", "firstName", "firstname")
			last := firstAny(m, "last_name", "lastName", "lastname")
			p.Name = strings.TrimSpace(first + " " + last)
		}
		if p.Email == "" && p.Name == "" {
			continue
		}
		out = append(out, p)
	}
	return out
}

func findRowArray(v any) []any {
	switch t := v.(type) {
	case []any:
		return t
	case map[string]any:
		for _, key := range []string{"results", "people", "items", "prospects", "data", "contacts"} {
			if child, ok := t[key]; ok {
				if rows := findRowArray(child); len(rows) > 0 {
					return rows
				}
			}
		}
	}
	return nil
}

func firstString(raw json.RawMessage, keys ...string) string {
	if len(raw) == 0 {
		return ""
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		var s string
		if json.Unmarshal(raw, &s) == nil {
			return s
		}
		return ""
	}
	return firstAny(m, keys...)
}

func firstAny(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if v, ok := m[k]; ok {
			if s, ok := v.(string); ok && strings.TrimSpace(s) != "" {
				return strings.TrimSpace(s)
			}
		}
	}
	return ""
}

func firstFloat(raw json.RawMessage, keys ...string) float64 {
	if len(raw) == 0 {
		return 0
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return 0
	}
	for _, k := range keys {
		switch n := m[k].(type) {
		case float64:
			return n
		case string:
			var f float64
			if _, err := fmt.Sscanf(n, "%f", &f); err == nil {
				return f
			}
		}
	}
	return 0
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
