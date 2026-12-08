package enrich

import (
	"context"
	"os"
	"testing"
	"time"
)

// Live check against the real API. Skipped unless ENRICH_LIVE_KEY is set, so the
// suite stays offline; run with:
//
//	ENRICH_LIVE_KEY=... go test ./internal/enrich/ -run TestLive -v
func TestLiveEnrich(t *testing.T) {
	key := os.Getenv("ENRICH_LIVE_KEY")
	if key == "" {
		t.Skip("ENRICH_LIVE_KEY not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	c := New("", key, 10)
	if !c.Available() {
		t.Fatal("client not available with a key")
	}

	balance, err := c.Balance(ctx)
	if err != nil {
		t.Fatalf("balance: %v", err)
	}
	if balance <= 0 {
		t.Fatalf("balance should be positive, got %v", balance)
	}
	t.Logf("balance: %.0f credits", balance)

	v, err := c.Validate(ctx, "test@gmail.com")
	if err != nil {
		t.Fatalf("validate: %v", err)
	}
	if v.Result == "" {
		t.Fatalf("validation returned no verdict: %+v", v)
	}
	t.Logf("validate test@gmail.com -> %s (%s, %.2f)", v.Result, v.Status, v.Confidence)
}
