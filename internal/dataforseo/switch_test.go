package dataforseo

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestSwitchNotConfigured(t *testing.T) {
	ctx := context.Background()
	s := NewSwitch(nil)
	if s.Available() {
		t.Fatal("empty switch must be unavailable")
	}
	if _, err := s.OrganicSERP(ctx, "crm", "", ""); !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("OrganicSERP err = %v, want ErrNotConfigured", err)
	}
	if _, err := s.RankedKeywords(ctx, "acme.com", 5); !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("RankedKeywords err = %v, want ErrNotConfigured", err)
	}
	var nilSwitch *Switch
	if nilSwitch.Available() {
		t.Fatal("nil switch must be unavailable, not panic")
	}
}

func TestSwitchForwardsAndSwaps(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"status_code":20000,"tasks":[{"status_code":20000,"cost":0.002,
			"result":[{"items":[{"type":"organic","rank_absolute":1,"title":"Acme","url":"https://acme.com"}]}]}]}`))
	}))
	defer srv.Close()

	c := New("user", "pass", 1)
	c.BaseURL = srv.URL
	s := NewSwitch(nil)
	s.Set(c)
	if !s.Available() {
		t.Fatal("switch with client must be available")
	}
	results, err := s.OrganicSERP(context.Background(), "crm", "", "")
	if err != nil || len(results) != 1 || results[0].URL != "https://acme.com" {
		t.Fatalf("OrganicSERP = %+v, %v", results, err)
	}

	s.Set(nil)
	if s.Available() {
		t.Fatal("switch cleared with nil must be unavailable")
	}
}
