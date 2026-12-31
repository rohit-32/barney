package agent

import (
	"reflect"
	"testing"
)

func TestTitleMatchesNormalizesAndMatchesBoundaries(t *testing.T) {
	targets := []string{"CTO", "VP Engineering", "Founder", "Head of Product", "Director of Engineering"}
	cases := []struct {
		title string
		want  bool
	}{
		{"CTO", true},
		{"Chief Technology Officer", true},
		{"CTO & Co-Founder", true},
		{"VP of Engineering", true},
		{"VP, Eng.", true},
		{"Vice President - Engineering", true},
		{"Co-Founder & CEO", true},
		{"Head of Product", true},
		{"Head of Product Design", true},
		{"Product Head", true},
		{"Engineering Director", true},
		{"Founder", true},
		{"CTO Assistant", false},
		{"Software Engineer", false},
		{"VP of Sales", false},
		{"Sales Director", false},
		{"Customer Success Manager", false},
		{"", false},
	}
	for _, tc := range cases {
		if got := titleMatches(tc.title, targets); got != tc.want {
			t.Errorf("titleMatches(%q) = %v, want %v", tc.title, got, tc.want)
		}
	}
}

func TestDecisionTitlesFallsBackByCompanySize(t *testing.T) {
	icp := []string{"CTO"}
	if got := decisionTitles(icp, 1000); !reflect.DeepEqual(got, icp) {
		t.Fatalf("ICP titles must win, got %v", got)
	}
	smallICP := decisionTitles([]string{"CTO"}, 10)
	if !titleMatches("Founder", smallICP) || !titleMatches("CTO", smallICP) {
		t.Fatalf("small-company ICP titles = %v, want CTO plus founder-level buyer", smallICP)
	}
	small := decisionTitles(nil, 10)
	if !titleMatches("Founder", small) || titleMatches("Director of Sales", small) {
		t.Fatalf("small-company fallback = %v", small)
	}
	large := decisionTitles(nil, 2000)
	if !titleMatches("CTO", large) || !titleMatches("VP Engineering", large) {
		t.Fatalf("large-company fallback = %v", large)
	}
}

func TestLeadSearchKeywordsAndLevels(t *testing.T) {
	keywords := leadSearchKeywords([]string{"VP Engineering", "CTO", "Founder"})
	for _, want := range []string{"vp engineering", "vp of engineering", "vice president engineering", "vice president of engineering", "chief technology officer", "co-founder"} {
		found := false
		for _, k := range keywords {
			if k == want {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("keywords %v missing %q", keywords, want)
		}
	}
	if len(keywords) > 25 {
		t.Fatalf("keywords = %d, want <= 25", len(keywords))
	}
	if levels := leadSearchLevels([]string{"CTO", "VP Engineering"}); !reflect.DeepEqual(levels, []string{"C-Team", "VP"}) {
		t.Fatalf("levels = %v, want [C-Team VP]", levels)
	}
	// Founder cannot be mapped to the provider's junior/other levels safely.
	if levels := leadSearchLevels([]string{"Founder"}); levels != nil {
		t.Fatalf("founder levels = %v, want nil", levels)
	}
}

func TestFounderAndCoFounderMatchBothWays(t *testing.T) {
	if !titleMatches("Founder", []string{"Co-Founder"}) || !titleMatches("Co-Founder", []string{"Founder"}) {
		t.Fatal("Founder and Co-Founder must be equivalent")
	}
}
