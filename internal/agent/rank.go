package agent

import (
	"sort"
	"strings"
	"time"

	"github.com/oc-products/barney/internal/store"
)

// signalRank is the hook order: hiring > funding > AI-built app > tech gap >
// incumbent agency > industry problem. Higher wins.
var signalRank = map[string]int{
	"HIRING_ROLE":        90,
	"FUNDING_ROUND":      82,
	"AI_BUILT_APP":       78,
	"TECH_STACK":         70,
	"INCUMBENT_AGENCY":   62,
	"NO_ONLINE_BOOKING":  52,
	"RUNNING_GOOGLE_ADS": 48,
	"NO_SCHEMA_MARKUP":   42,
	"BLOG_STALE":         34,
	"BLOCKS_AI_CRAWLERS": 26,
	"SITE_PAGE_COUNT":    20,
}

// DefaultConfidence is used when a profiler signal has no measured strength.
const DefaultConfidence = 0.6

// RankSignals returns usable observations ordered by hook strength. Signals
// older than 45 days lose half their rank; older than 90 days are not hooks.
func RankSignals(obs []store.Observation, now time.Time) []store.Observation {
	type scored struct {
		obs   store.Observation
		score float64
	}
	var keep []scored
	for _, o := range obs {
		rank, ok := signalRank[o.Code]
		if !ok {
			continue
		}
		age := now.Sub(store.ParseStamp(o.ObservedAt))
		if o.ObservedAt == "" {
			age = 0
		}
		if age > 90*24*time.Hour {
			continue
		}
		conf := o.Confidence
		if conf <= 0 {
			conf = DefaultConfidence
		}
		s := float64(rank) * conf
		if age > 45*24*time.Hour {
			s /= 2
		}
		keep = append(keep, scored{obs: o, score: s})
	}
	sort.SliceStable(keep, func(i, j int) bool {
		if keep[i].score == keep[j].score {
			return keep[i].obs.ObservedAt > keep[j].obs.ObservedAt
		}
		return keep[i].score > keep[j].score
	})
	out := make([]store.Observation, len(keep))
	for i := range keep {
		out[i] = keep[i].obs
	}
	return out
}

// BestSignal is the single hook for one email.
func BestSignal(obs []store.Observation, now time.Time) (store.Observation, bool) {
	ranked := RankSignals(obs, now)
	if len(ranked) == 0 {
		return store.Observation{}, false
	}
	return ranked[0], true
}

// ScoreCompany turns observations into a 0-100 score. Confirmed, recent
// signals dominate; a company with no signal scores 0 and is not drafted.
func ScoreCompany(obs []store.Observation, now time.Time) int {
	ranked := RankSignals(obs, now)
	if len(ranked) == 0 {
		return 0
	}
	score := 0
	for i, o := range ranked {
		if i >= 3 {
			break
		}
		rank := signalRank[o.Code]
		if i == 0 {
			score += rank
		} else {
			score += rank / 3
		}
	}
	if score > 100 {
		score = 100
	}
	if score < 0 {
		score = 0
	}
	return score
}

// ProspectScore ranks a person by title and verification.
func ProspectScore(title, emailStatus string, base int) int {
	score := base/2 + 10
	switch {
	case hasAny(title, "cto", "vp engineering", "vp of engineering", "head of engineering", "founder", "co-founder", "ceo", "owner"):
		score += 30
	case hasAny(title, "head of product", "vp product", "director of engineering", "engineering manager", "chief"):
		score += 20
	default:
		score += 5
	}
	switch emailStatus {
	case "verified":
		score += 15
	case "risky":
		score -= 10
	case "invalid":
		score -= 40
	}
	return clamp(score, 0, 100)
}

func hasAny(s string, needles ...string) bool {
	lower := strings.ToLower(s)
	for _, n := range needles {
		if strings.Contains(lower, n) {
			return true
		}
	}
	return false
}

func clamp(n, lo, hi int) int {
	if n < lo {
		return lo
	}
	if n > hi {
		return hi
	}
	return n
}
