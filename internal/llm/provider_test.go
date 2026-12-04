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
