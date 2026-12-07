package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"
)

// Providers lists the model providers in fallback preference order.
var Providers = []string{"anthropic", "openai", "commandcode"}

// KeyName maps a provider to the secret that holds its key.
func KeyName(provider string) string {
	switch strings.ToLower(provider) {
	case "anthropic":
		return "ANTHROPIC_API_KEY"
	case "openai":
		return "OPENAI_API_KEY"
	case "commandcode":
		return "COMMANDCODE_API_KEY"
	}
	return ""
}

// ProviderFor maps a secret name back to its provider.
func ProviderFor(secret string) string {
	for _, p := range Providers {
		if KeyName(p) == secret {
			return p
		}
	}
	return ""
}

// BaseURL is the API root for a provider. CommandCode lives under /provider/v1;
// the bare /v1 path does not exist.
func BaseURL(provider string) string {
	switch strings.ToLower(provider) {
	case "commandcode":
		return "https://api.commandcode.ai/provider/v1"
	case "openai":
		return "https://api.openai.com/v1"
	}
	return ""
}

// DefaultModel is used when a provider has a key but no model was chosen.
func DefaultModel(provider string) string {
	switch strings.ToLower(provider) {
	case "anthropic":
		return "claude-sonnet-4-20250514"
	case "openai":
		return "gpt-4o-mini"
	case "commandcode":
		return DefaultCommandCodeModel
	}
	return ""
}

// Resolve builds the client for the first provider that has a key. lookup
// returns a secret by name and may consult the environment before the store.
func Resolve(lookup func(string) string, provider, model string) Client {
	provider = strings.ToLower(strings.TrimSpace(provider))
	if provider == "" {
		for _, p := range Providers {
			if lookup(KeyName(p)) != "" {
				provider = p
				break
			}
		}
	}
	key := lookup(KeyName(provider))
	if key == "" {
		return nil
	}
	if strings.TrimSpace(model) == "" {
		model = DefaultModel(provider)
	}
	return New(provider, key, model, BaseURL(provider), nil)
}

// ModelInfo is one selectable model.
type ModelInfo struct {
	ID        string   `json:"id"`
	Name      string   `json:"name"`
	Endpoints []string `json:"endpoints,omitempty"`
}

// ListModels fetches a provider's catalogue. Only models the client can call
// are returned: Anthropic-format /messages for CommandCode, chat completions
// for OpenAI.
func ListModels(ctx context.Context, provider, key string, httpClient *http.Client) ([]ModelInfo, error) {
	if key == "" {
		return nil, fmt.Errorf("%s key is not set", provider)
	}
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 30 * time.Second}
	}
	provider = strings.ToLower(provider)
	base := BaseURL(provider)
	if base == "" {
		return nil, fmt.Errorf("unknown provider %q", provider)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/models", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("authorization", "Bearer "+key)
	req.Header.Set("x-api-key", key)
	req.Header.Set("anthropic-version", "2023-06-01")
	res, err := httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	payload, _ := io.ReadAll(io.LimitReader(res.Body, 2<<20))
	if res.StatusCode >= 300 {
		return nil, fmt.Errorf("%s models: %d %s", provider, res.StatusCode, truncate(string(payload), 200))
	}
	usable := "/chat/completions"
	if provider == "anthropic" || provider == "commandcode" {
		usable = "/messages"
	}
	list, err := parseModels(bytes.NewReader(payload), usable)
	if err != nil {
		return nil, fmt.Errorf("%s models: %w", provider, err)
	}
	return list, nil
}

// parseModels keeps only models that advertise the endpoint we actually call.
// A model with no endpoint metadata is kept: older catalogues omit the field.
func parseModels(r io.Reader, usable string) ([]ModelInfo, error) {
	var out struct {
		Data []struct {
			ID                 string   `json:"id"`
			Name               string   `json:"name"`
			SupportedEndpoints []string `json:"supported_endpoints"`
		} `json:"data"`
	}
	if err := json.NewDecoder(r).Decode(&out); err != nil {
		return nil, err
	}
	list := make([]ModelInfo, 0, len(out.Data))
	for _, m := range out.Data {
		if len(m.SupportedEndpoints) > 0 && !contains(m.SupportedEndpoints, usable) {
			continue
		}
		name := m.Name
		if name == "" {
			name = m.ID
		}
		list = append(list, ModelInfo{ID: m.ID, Name: name, Endpoints: m.SupportedEndpoints})
	}
	sort.Slice(list, func(i, j int) bool { return list[i].ID < list[j].ID })
	return list, nil
}

func contains(list []string, want string) bool {
	for _, v := range list {
		if v == want {
			return true
		}
	}
	return false
}
