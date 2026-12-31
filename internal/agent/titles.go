package agent

import "strings"

// Decision-maker title matching lives here so enrichment, scoring and writing
// agree on who counts. Raw titles are never rewritten; matching expands common
// acronyms and ignores filler words, then compares whole phrases.

var titleAcronyms = map[string]string{
	"ceo":       "chief executive officer",
	"cto":       "chief technology officer",
	"coo":       "chief operating officer",
	"cfo":       "chief financial officer",
	"cmo":       "chief marketing officer",
	"cro":       "chief revenue officer",
	"cpo":       "chief product officer",
	"cio":       "chief information officer",
	"cdo":       "chief data officer",
	"vp":        "vice president",
	"svp":       "senior vice president",
	"evp":       "executive vice president",
	"sr":        "senior",
	"jr":        "junior",
	"eng":       "engineering",
	"engr":      "engineering",
	"ops":       "operations",
	"mktg":      "marketing",
	"mgmt":      "management",
	"hr":        "human resources",
	"biz":       "business",
	"cofounder": "founder",
}

var titleStopwords = map[string]bool{
	"of": true, "and": true, "the": true, "for": true, "in": true,
	"at": true, "to": true, "a": true, "an": true, "co": true,
}

// juniorTitleWords reject support and student titles that can otherwise carry
// a senior word ("assistant to the CTO").
var juniorTitleWords = map[string]bool{
	"intern": true, "internship": true, "assistant": true,
	"trainee": true, "student": true, "apprentice": true,
}

// defaultDecisionTitles is the fallback when the workspace has no ICP titles.
// Ordered loosely from smallest-company buyers to enterprise buyers so the
// first 25 provider keywords cover the common cases.
var defaultDecisionTitles = []string{
	"founder", "co-founder", "ceo", "owner", "managing director",
	"cto", "coo", "cfo", "cmo", "cro", "cpo", "chief",
	"vp", "head of", "director",
}

// decisionTitles returns the ICP's titles, or a size-aware decision-maker set
// when the ICP has none. Authority moves down the org chart as companies grow.
func decisionTitles(icpTitles []string, size int) []string {
	var out []string
	for _, t := range icpTitles {
		if t = strings.TrimSpace(t); t != "" {
			out = append(out, t)
		}
	}
	if len(out) > 0 {
		// Authority moves down the org chart as companies grow: at small
		// companies the founder/owner-level buyer counts even when the ICP
		// names a functional title.
		switch {
		case size > 0 && size <= 20:
			return mergeTitles(out, []string{"founder", "co-founder", "ceo", "owner", "managing director"})
		case size > 20 && size <= 100:
			return mergeTitles(out, []string{"founder", "co-founder", "ceo"})
		}
		return out
	}
	switch {
	case size <= 0:
		return defaultDecisionTitles
	case size <= 20:
		return []string{"founder", "co-founder", "ceo", "owner", "managing director"}
	case size <= 100:
		return []string{"founder", "co-founder", "ceo", "head of", "director"}
	case size <= 500:
		return []string{"ceo", "cto", "coo", "cfo", "vp", "head of", "director"}
	default:
		return []string{"ceo", "cto", "coo", "cfo", "cmo", "chief", "vice president", "director"}
	}
}

// mergeTitles adds missing titles case-insensitively while preserving order.
func mergeTitles(base, extra []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(base)+len(extra))
	for _, list := range [][]string{base, extra} {
		for _, t := range list {
			t = strings.TrimSpace(t)
			if t == "" || seen[strings.ToLower(t)] {
				continue
			}
			seen[strings.ToLower(t)] = true
			out = append(out, t)
		}
	}
	return out
}

// titleTokens lowercases, replaces punctuation, expands acronyms, drops filler
// words and returns canonical tokens. "VP, Eng." and "Vice President of
// Engineering" both become [vice president engineering].
func titleTokens(s string) []string {
	clean := strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			return r
		case r >= 'A' && r <= 'Z':
			return r + ('a' - 'A')
		default:
			return ' '
		}
	}, s)
	var out []string
	for _, tok := range strings.Fields(clean) {
		if titleStopwords[tok] {
			continue
		}
		if exp, ok := titleAcronyms[tok]; ok {
			out = append(out, strings.Fields(exp)...)
			continue
		}
		out = append(out, tok)
	}
	return out
}

// rawTokens returns lowercased words without expansion or stopword removal.
// Used to spot junior modifiers before matching.
func rawTokens(s string) []string {
	clean := strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			return r
		}
		return ' '
	}, strings.ToLower(s))
	return strings.Fields(clean)
}

func containsPhrase(tokens, want []string) bool {
	if len(want) == 0 || len(tokens) < len(want) {
		return false
	}
	if len(want) == 1 {
		for _, t := range tokens {
			if t == want[0] {
				return true
			}
		}
		return false
	}
	for i := 0; i+len(want) <= len(tokens); i++ {
		match := true
		for j := range want {
			if tokens[i+j] != want[j] {
				match = false
				break
			}
		}
		if match {
			return true
		}
	}
	return false
}

// titleMatches reports whether title is one of the target decision-maker
// titles. Whole normalized phrases must match; junior/support titles never do.
func titleMatches(title string, targets []string) bool {
	for _, tok := range rawTokens(title) {
		if juniorTitleWords[tok] {
			return false
		}
	}
	tokens := titleTokens(title)
	if len(tokens) == 0 {
		return false
	}
	for _, target := range targets {
		want := titleTokens(target)
		if containsPhrase(tokens, want) || containsReversedPhrase(tokens, want) {
			return true
		}
	}
	return false
}

// containsReversedPhrase accepts the common "Engineering Director" /
// "Product Head" order when the ICP wrote "Director of Engineering" /
// "Head of Product".
func containsReversedPhrase(tokens, want []string) bool {
	if len(want) < 2 {
		return false
	}
	rev := make([]string, len(want))
	for i := range want {
		rev[i] = want[len(want)-1-i]
	}
	return containsPhrase(tokens, rev)
}

// leadSearchKeywords expands ICP titles into provider jobTitle contains-match
// keywords, including the "of" forms providers use ("VP of Engineering").
// The Lead Finder accepts at most 25.
func leadSearchKeywords(targets []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, 25)
	add := func(s string) {
		s = strings.TrimSpace(strings.Join(strings.Fields(s), " "))
		if s == "" || seen[strings.ToLower(s)] || len(out) >= 25 {
			return
		}
		seen[strings.ToLower(s)] = true
		out = append(out, s)
	}
	for _, target := range targets {
		target = strings.TrimSpace(target)
		if target == "" {
			continue
		}
		raw := rawTokens(target)
		expanded := expandTitleWords(raw)
		for _, words := range [][]string{raw, expanded} {
			add(strings.Join(words, " "))
			add(strings.Join(insertSeniorityOf(words), " "))
		}
		for _, tok := range raw {
			if tok == "founder" {
				add("co-founder")
				add("co founder")
				break
			}
		}
		if len(out) >= 25 {
			break
		}
	}
	return out
}

func expandTitleWords(words []string) []string {
	out := make([]string, 0, len(words))
	for _, w := range words {
		if exp, ok := titleAcronyms[w]; ok {
			out = append(out, strings.Fields(exp)...)
			continue
		}
		out = append(out, w)
	}
	return out
}

// insertSeniorityOf adds "of" between a seniority word and the following role
// word when absent: [vp engineering] -> [vp of engineering].
func insertSeniorityOf(words []string) []string {
	out := make([]string, 0, len(words)+1)
	for i, w := range words {
		out = append(out, w)
		if i == len(words)-1 || words[i+1] == "of" {
			continue
		}
		switch w {
		case "vp", "svp", "evp", "head", "director", "president":
			out = append(out, "of")
		}
	}
	return out
}

// leadSearchLevels maps target titles to Lead Finder jobLevel enums. If any
// target cannot be mapped safely (for example Founder/Owner), it returns nil:
// filtering on levels would then risk excluding valid decision makers.
func leadSearchLevels(targets []string) []string {
	mapped := map[string]bool{}
	any := false
	for _, target := range targets {
		toks := titleTokens(target)
		if len(toks) == 0 {
			continue
		}
		any = true
		switch {
		case containsPhrase(toks, []string{"chief"}):
			mapped["C-Team"] = true
		case containsPhrase(toks, []string{"vice", "president"}):
			mapped["VP"] = true
		case containsPhrase(toks, []string{"director"}):
			mapped["Director"] = true
		case containsPhrase(toks, []string{"head"}), containsPhrase(toks, []string{"manager"}), containsPhrase(toks, []string{"lead"}):
			mapped["Manager"] = true
		default:
			return nil
		}
	}
	if !any {
		return nil
	}
	var out []string
	for _, level := range []string{"C-Team", "VP", "Director", "Manager"} {
		if mapped[level] {
			out = append(out, level)
		}
	}
	return out
}

// leadSearchExcludeTitles narrows provider results before reveal credits are
// spent; the local matcher still applies the full rule afterwards.
func leadSearchExcludeTitles() []string {
	return []string{"intern", "assistant", "trainee", "student", "apprentice"}
}
