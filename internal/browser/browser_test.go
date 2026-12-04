package browser

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestHTTPFallbackRendersAndValidates(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`<html><head><title>Acme</title></head><body>Lovable + Supabase</body></html>`))
	}))
	defer srv.Close()

	// The fallback client must refuse loopback, so this exercises refusal.
	r := New(Config{}, nil)
	page, err := r.Render(context.Background(), srv.URL, Options{})
	if err == nil {
		t.Fatalf("loopback must be refused, got page %q", page.HTML)
	}
	if !strings.Contains(err.Error(), "ssrf") {
		t.Fatalf("expected ssrf refusal, got %v", err)
	}
	if r.Name() != "http" {
		t.Fatalf("no browser configured should report the http renderer, got %q", r.Name())
	}
}

func TestValidatePublicURL(t *testing.T) {
	bad := []string{"file:///etc/passwd", "javascript:alert(1)", "http://localhost:8080", "http://127.0.0.1", "http://169.254.169.254/latest", "http://10.0.0.5", "http://foo.internal"}
	for _, raw := range bad {
		u := mustParse(t, raw)
		if err := ValidatePublicURL(u); err == nil {
			t.Errorf("%s should be rejected", raw)
		}
	}
	if err := ValidatePublicURL(mustParse(t, "https://acme.com/about")); err != nil {
		t.Errorf("public URL rejected: %v", err)
	}
}

func TestDegradedReportsReason(t *testing.T) {
	d := &degraded{err: errString("boom"), fallback: &httpRenderer{client: safeClient(nil)}}
	if d.Available() {
		t.Fatal("degraded renderer must report unavailable")
	}
	if !strings.Contains(d.Name(), "boom") {
		t.Fatalf("reason missing from name: %s", d.Name())
	}
}

type errString string

func (e errString) Error() string { return string(e) }

func mustParse(t *testing.T, raw string) *url.URL {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return u
}
