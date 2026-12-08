package llm

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

// Reasoning models answer with a thinking block before the text block. Reading
// content[0] returned "" and the caller silently fell back to its defaults.
func TestCompleteSkipsThinkingBlock(t *testing.T) {
	reply := `{"content":[{"type":"thinking","thinking":"considering..."},
		{"type":"text","text":"{\"a\":1}"}],"stop_reason":"end_turn"}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(json.RawMessage(reply))
	}))
	defer srv.Close()

	a := &anthropic{provider: "test", key: "k", model: "m", base: srv.URL, http: srv.Client()}
	got, err := a.Complete(context.Background(), "sys", "user")
	if err != nil {
		t.Fatal(err)
	}
	if got != `{"a":1}` {
		t.Fatalf("got %q, want the text block only", got)
	}
}

// A reply with no text block must be an error, not an empty string that looks
// like a model answer.
func TestCompleteRejectsReplyWithoutText(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"content":[{"type":"thinking","thinking":"hmm"}]}`))
	}))
	defer srv.Close()
	a := &anthropic{provider: "test", key: "k", model: "m", base: srv.URL, http: srv.Client()}
	if _, err := a.Complete(context.Background(), "s", "u"); err == nil {
		t.Fatal("expected an error when there is no text block")
	}
}
