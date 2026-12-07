package llm

import (
	"strings"
	"testing"
)

// The reported name must follow LLM_PROVIDER, because the UI now reads it
// instead of guessing from which keys exist.
func TestProviderNameFollowsSelection(t *testing.T) {
	cases := []struct {
		provider, wantPrefix string
	}{
		{"anthropic", "anthropic:"},
		{"openai", "openai:"},
		{"commandcode", "commandcode:"},
	}
	for _, c := range cases {
		client := New(c.provider, "key", "", "", nil)
		if client == nil {
			t.Fatalf("%s client is nil", c.provider)
		}
		if !strings.HasPrefix(client.Name(), c.wantPrefix) {
			t.Errorf("%s reports %q", c.provider, client.Name())
		}
	}
}

func TestCommandCodeIsToolCapable(t *testing.T) {
	client := New("commandcode", "key", "", "", nil)
	if !SupportsTools(client) {
		t.Fatal("CommandCode must implement tool calling, so it can drive the assistant")
	}
}

// CommandCode's API lives under /provider/v1; the bare /v1 path 404s.
func TestCommandCodeUsesProviderBase(t *testing.T) {
	if got := BaseURL("commandcode"); got != "https://api.commandcode.ai/provider/v1" {
		t.Fatalf("base url = %q", got)
	}
	client := New("commandcode", "key", "", "", nil)
	if client == nil || !SupportsTools(client) {
		t.Fatal("commandcode client must be tool capable")
	}
	if got := client.Name(); got == "" || !strings.HasPrefix(got, "commandcode:") {
		t.Fatalf("name = %q", got)
	}
}

// The saved choice must beat env and key presence, and an empty choice must
// fall back to the first provider that has a key.
func TestResolvePrefersSavedThenKeys(t *testing.T) {
	keys := map[string]string{"OPENAI_API_KEY": "sk-openai", "COMMANDCODE_API_KEY": "cmd-key"}
	lookup := func(name string) string { return keys[name] }

	client := Resolve(lookup, "commandcode", "claude-sonnet-4-6")
	if client == nil || client.Name() != "commandcode:claude-sonnet-4-6" {
		t.Fatalf("saved choice ignored: %v", client)
	}

	// Anthropic has no key here, so key presence picks OpenAI.
	if got := Resolve(lookup, "", ""); got == nil || got.Name() != "openai:gpt-4o-mini" {
		t.Fatalf("key fallback = %v", got)
	}
	if got := Resolve(func(string) string { return "" }, "", ""); got != nil {
		t.Fatalf("no keys must yield a nil client, got %v", got.Name())
	}
}

func TestModelCatalogueFiltersByLane(t *testing.T) {
	// A body shaped like CommandCode's: Claude models advertise /messages only.
	body := `{"object":"list","data":[
		{"id":"claude-sonnet-4-6","name":"Claude Sonnet 4.6","supported_endpoints":["/messages"]},
		{"id":"gpt-5.4-mini","name":"GPT-5.4 Mini","supported_endpoints":["/chat/completions","/responses"]}
	]}`
	models, err := parseModels(strings.NewReader(body), "/messages")
	if err != nil {
		t.Fatal(err)
	}
	if len(models) != 1 || models[0].ID != "claude-sonnet-4-6" {
		t.Fatalf("messages lane should keep only Claude: %+v", models)
	}
	chat, err := parseModels(strings.NewReader(body), "/chat/completions")
	if err != nil {
		t.Fatal(err)
	}
	if len(chat) != 1 || chat[0].ID != "gpt-5.4-mini" {
		t.Fatalf("chat lane should keep only GPT: %+v", chat)
	}
}
