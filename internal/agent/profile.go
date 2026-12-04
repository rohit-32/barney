package agent

import (
	"context"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/oc-products/barney/internal/store"
)

var (
	reTitle   = regexp.MustCompile(`(?is)<title[^>]*>(.*?)</title>`)
	reDesc    = regexp.MustCompile(`(?is)<meta[^>]+name=["']description["'][^>]+content=["']([^"']*)`)
	reDescAlt = regexp.MustCompile(`(?is)<meta[^>]+content=["']([^"']*)["'][^>]+name=["']description["']`)
	reSize    = regexp.MustCompile(`(?i)(\d{2,4})\s*(?:employees|people|team members)`)
	reFunding = regexp.MustCompile(`(?i)(series [a-c]\b|seed round|raised\s+\$?[\d.,]+\s?[mk]|backed by)`)
	reCareers = regexp.MustCompile(`(?i)href=["'][^"']*(careers|jobs)[^"']*["']|we(?:'|&#39;|’)re hiring|open roles`)
	reBuiltBy = regexp.MustCompile(`(?i)(built by|designed by|site by|made by|web agency)`)
	reLinks   = regexp.MustCompile(`(?i)href=["'][^"'#]+["']`)
)

// profile fetches public pages and derives ranked observations. It is the only
// place a company's public site is touched.
func (a *Agent) profile(ctx context.Context, s *State) (*State, error) {
	companies, err := a.Store.CompaniesByStatus(ctx, "new", 10)
	if err != nil {
		return s, err
	}
	profiled := 0
	for _, c := range companies {
		html, _, err := a.Fetch(ctx, "https://"+c.Domain)
		if err != nil {
			// A dead site is not a lead. Record the reason and move on.
			_ = a.Store.SetCompanyStatus(ctx, c.ID, "excluded", "unreachable site")
			continue
		}
		f := analyzeHTML(html, c.Domain)
		score := ScoreCompany(f.observations(c.ID), a.now())
		status := "profiled"
		if score < 40 {
			status = "low_score"
		}
		_ = a.Store.UpdateCompanyProfile(ctx, c.ID, firstNonEmptyStr(c.Name, f.Name), f.Size, f.Geo, status, score)
		for _, o := range f.obs {
			_ = a.Store.AddObservation(ctx, c.ID, o.code, o.value, o.evidence, o.confidence)
		}
		// Robots and schema are cheap second fetches; only after the page is real.
		if robots, _, err := a.Fetch(ctx, "https://"+c.Domain+"/robots.txt"); err == nil && blocksAICrawlers(robots) {
			_ = a.Store.AddObservation(ctx, c.ID, "BLOCKS_AI_CRAWLERS", "robots.txt disallows GPTBot", "robots.txt", 0.9)
		}
		if a.Ranks != nil && a.Ranks.Available() {
			if kws, err := a.Ranks.RankedKeywords(ctx, c.Domain, 20); err == nil && len(kws) > 0 {
				top := kws[0]
				_ = a.Store.AddObservation(ctx, c.ID, "SERP_RANK",
					fmt.Sprintf("ranks #%d for %q", top.Position, top.Keyword), "dataforseo labs", 0.7)
			}
		}
		profiled++
	}
	a.logEvent(ctx, "profile", fmt.Sprintf("%d companies profiled", profiled), false)
	s.Result = fmt.Sprintf("%d profiled", profiled)
	return s, nil
}

type finding struct {
	code       string
	value      string
	evidence   string
	confidence float64
}

type findings struct {
	Name string
	Size int
	Geo  string
	obs  []finding
}

func (f findings) observations(companyID string) []store.Observation {
	out := make([]store.Observation, 0, len(f.obs))
	for _, o := range f.obs {
		out = append(out, store.Observation{CompanyID: companyID, Code: o.code, Value: o.value, Confidence: o.confidence, Evidence: o.evidence})
	}
	return out
}

// analyzeHTML is pure: HTML in, findings out. Tests feed fixtures here.
func analyzeHTML(html, domainName string) findings {
	lower := strings.ToLower(html)
	var f findings
	if m := reTitle.FindStringSubmatch(html); len(m) > 1 {
		f.Name = strings.TrimSpace(stripTags(m[1]))
	}
	if m := reDesc.FindStringSubmatch(html); len(m) > 1 {
		f.obs = append(f.obs, finding{"SITE_DESCRIPTION", strings.TrimSpace(m[1]), "meta description", 0.5})
	} else if m := reDescAlt.FindStringSubmatch(html); len(m) > 1 {
		f.obs = append(f.obs, finding{"SITE_DESCRIPTION", strings.TrimSpace(m[1]), "meta description", 0.5})
	}
	if m := reSize.FindStringSubmatch(html); len(m) > 1 {
		if n, err := strconv.Atoi(m[1]); err == nil {
			f.Size = n
		}
	}
	f.Geo = tldGeo(domainName)

	var tech []string
	switch {
	case strings.Contains(lower, "lovable"):
		tech = append(tech, "Lovable")
	case strings.Contains(lower, "bolt.new") || strings.Contains(lower, "bolt.new"):
		tech = append(tech, "Bolt.new")
	case strings.Contains(lower, "replit"):
		tech = append(tech, "Replit")
	case strings.Contains(lower, "v0.dev") || strings.Contains(lower, "v0 by vercel"):
		tech = append(tech, "v0")
	}
	if strings.Contains(lower, "supabase") {
		tech = append(tech, "Supabase")
	}
	if strings.Contains(lower, "__next_data__") || strings.Contains(lower, "/_next/") {
		tech = append(tech, "Next.js")
	}
	if strings.Contains(lower, "react") {
		tech = append(tech, "React")
	}
	if strings.Contains(lower, "wp-content") {
		tech = append(tech, "WordPress")
	}
	if strings.Contains(lower, "shopify") {
		tech = append(tech, "Shopify")
	}
	if strings.Contains(lower, "webflow") {
		tech = append(tech, "Webflow")
	}
	if strings.Contains(lower, "react native") {
		tech = append(tech, "React Native")
	}
	if len(tech) > 0 {
		f.obs = append(f.obs, finding{"TECH_STACK", strings.Join(dedupe(tech), " + "), "homepage markers", 0.8})
	}
	if containsAnyLower(lower, "lovable", "bolt.new", "replit", "v0.dev") && strings.Contains(lower, "supabase") {
		f.obs = append(f.obs, finding{"AI_BUILT_APP", "AI builder + Supabase", "homepage markers", 0.85})
	}
	if !strings.Contains(lower, "application/ld+json") {
		f.obs = append(f.obs, finding{"NO_SCHEMA_MARKUP", "no structured data", "no ld+json", 0.9})
	}
	if reFunding.MatchString(html) {
		f.obs = append(f.obs, finding{"FUNDING_ROUND", matchText(reFunding, html), "homepage copy", 0.6})
	}
	if reCareers.MatchString(lower) {
		f.obs = append(f.obs, finding{"HIRING_ROLE", "careers or open roles", "careers link", 0.55})
	}
	if reBuiltBy.MatchString(lower) {
		f.obs = append(f.obs, finding{"INCUMBENT_AGENCY", matchText(reBuiltBy, html), "footer copy", 0.6})
	}
	if strings.Contains(lower, "googleads") || strings.Contains(lower, "gtag/js?id=aw-") || strings.Contains(lower, "google_conversion") {
		f.obs = append(f.obs, finding{"RUNNING_GOOGLE_ADS", "Google Ads tag detected", "page scripts", 0.7})
	}
	if n := len(reLinks.FindAllString(html, 200)); n < 8 {
		f.obs = append(f.obs, finding{"SITE_PAGE_COUNT", fmt.Sprintf("%d pages linked", n), "homepage links", 0.5})
	}
	return f
}

func blocksAICrawlers(robots string) bool {
	lower := strings.ToLower(robots)
	i := strings.Index(lower, "gptbot")
	if i < 0 {
		return false
	}
	tail := lower[i:]
	end := strings.Index(tail, "user-agent:")
	if end < 0 {
		end = len(tail)
	}
	return strings.Contains(tail[:end], "disallow: /")
}

func tldGeo(d string) string {
	switch {
	case strings.HasSuffix(d, ".co.uk") || strings.HasSuffix(d, ".uk"):
		return "UK"
	case strings.HasSuffix(d, ".de"):
		return "DE"
	case strings.HasSuffix(d, ".nl"):
		return "NL"
	case strings.HasSuffix(d, ".fr"):
		return "FR"
	case strings.HasSuffix(d, ".es"):
		return "ES"
	case strings.HasSuffix(d, ".it"):
		return "IT"
	case strings.HasSuffix(d, ".se"):
		return "SE"
	case strings.HasSuffix(d, ".ca"):
		return "CA"
	case strings.HasSuffix(d, ".au"):
		return "AU"
	case strings.HasSuffix(d, ".in"):
		return "IN"
	default:
		return ""
	}
}

func stripTags(s string) string {
	var b strings.Builder
	inTag := false
	for _, r := range s {
		switch {
		case r == '<':
			inTag = true
		case r == '>':
			inTag = false
		case !inTag:
			b.WriteRune(r)
		}
	}
	return strings.TrimSpace(htmlUnescape(b.String()))
}

func htmlUnescape(s string) string {
	return strings.NewReplacer("&amp;", "&", "&lt;", "<", "&gt;", ">", "&#39;", "'", "&quot;", `"`, "&nbsp;", " ").Replace(s)
}

func matchText(re *regexp.Regexp, s string) string {
	m := re.FindString(s)
	return strings.TrimSpace(m)
}

func dedupe(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, v := range in {
		if !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	return out
}

func containsAnyLower(s string, needles ...string) bool {
	for _, n := range needles {
		if strings.Contains(s, n) {
			return true
		}
	}
	return false
}

func firstNonEmptyStr(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

// SiteFacts is the setup wizard's view of a homepage.
type SiteFacts struct {
	Name        string
	Description string
	Tech        []string
	AIBuilt     bool
}

// SiteFactsFromHTML is pure and safe to call on an empty document.
func SiteFactsFromHTML(html string) SiteFacts {
	f := analyzeHTML(html, "")
	facts := SiteFacts{Name: f.Name}
	for _, o := range f.obs {
		switch o.code {
		case "SITE_DESCRIPTION":
			facts.Description = o.value
		case "TECH_STACK":
			facts.Tech = strings.Split(o.value, " + ")
		case "AI_BUILT_APP":
			facts.AIBuilt = true
		}
	}
	return facts
}
