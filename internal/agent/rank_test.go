package agent

import (
	"testing"
	"time"

	"github.com/oc-products/barney/internal/store"
)

func obs(code string, age time.Duration, conf float64) store.Observation {
	return store.Observation{Code: code, Value: code, Confidence: conf, ObservedAt: time.Now().UTC().Add(-age).Format(store.TimeFormat)}
}

func TestRankSignalsHiringBeatsFunding(t *testing.T) {
	now := time.Now().UTC()
	ranked := RankSignals([]store.Observation{
		obs("FUNDING_ROUND", 0, 1.0),
		obs("HIRING_ROLE", 0, 1.0),
		obs("NO_SCHEMA_MARKUP", 0, 1.0),
	}, now)
	if len(ranked) != 3 {
		t.Fatalf("want 3 ranked, got %d", len(ranked))
	}
	if ranked[0].Code != "HIRING_ROLE" || ranked[1].Code != "FUNDING_ROUND" {
		t.Fatalf("unexpected order: %s, %s", ranked[0].Code, ranked[1].Code)
	}
}

func TestRankSignalsExpiryAndHalfLife(t *testing.T) {
	now := time.Now().UTC()
	fresh := obs("HIRING_ROLE", 0, 0.6)
	old := obs("HIRING_ROLE", 60*24*time.Hour, 1.0)
	expired := obs("FUNDING_ROUND", 120*24*time.Hour, 1.0)
	ranked := RankSignals([]store.Observation{fresh, old, expired}, now)
	if len(ranked) != 2 {
		t.Fatalf("expired signal should be dropped, got %d", len(ranked))
	}
	// fresh: 90*0.6 = 54; old: 90*1.0/2 = 45
	if ranked[0].ObservedAt != fresh.ObservedAt {
		t.Fatalf("fresh signal should outrank the stale one")
	}
}

func TestScoreCompanyClamped(t *testing.T) {
	now := time.Now().UTC()
	score := ScoreCompany([]store.Observation{
		obs("HIRING_ROLE", 0, 1), obs("FUNDING_ROUND", 0, 1), obs("AI_BUILT_APP", 0, 1),
	}, now)
	if score != 100 {
		t.Fatalf("want clamped 100, got %d", score)
	}
	if ScoreCompany(nil, now) != 0 {
		t.Fatal("no signals must score 0")
	}
}
