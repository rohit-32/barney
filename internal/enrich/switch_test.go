package enrich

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
	if _, err := s.DomainSearch(ctx, []string{"acme.com"}, 5); !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("DomainSearch err = %v, want ErrNotConfigured", err)
	}
	if _, err := s.Validate(ctx, "a@acme.com"); !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("Validate err = %v, want ErrNotConfigured", err)
	}
	if _, err := s.ReverseLookup(ctx, "a@acme.com"); !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("ReverseLookup err = %v, want ErrNotConfigured", err)
	}
	if _, err := s.Balance(ctx); !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("Balance err = %v, want ErrNotConfigured", err)
	}
	var nilSwitch *Switch
	if nilSwitch.Available() {
		t.Fatal("nil switch must be unavailable, not panic")
	}
}

func TestSwitchForwardsAndSwaps(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"success":true,"data":{"balance":42},"meta":{}}`))
	}))
	defer srv.Close()

	s := NewSwitch(nil)
	s.Set(New(srv.URL, "key", 100))
	if !s.Available() {
		t.Fatal("switch with client must be available")
	}
	bal, err := s.Balance(context.Background())
	if err != nil || bal != 42 {
		t.Fatalf("Balance = %v, %v; want 42, nil", bal, err)
	}

	s.Set(nil)
	if s.Available() {
		t.Fatal("switch cleared with nil must be unavailable")
	}
	if _, err := s.Balance(context.Background()); !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("Balance after clear err = %v, want ErrNotConfigured", err)
	}
}
