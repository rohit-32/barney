package agent

import (
	"context"
	"fmt"
	"strings"

	"github.com/oc-products/barney/internal/domain"
)

// discover turns the ICP into searches, then keeps normalised, de-duped
// company domains. Directory and agency results are recorded as excluded so
// the dashboard can show why they never enter the pipeline.
func (a *Agent) discover(ctx context.Context, s *State) (*State, error) {
	icp, _, _, _, _, _ := a.Store.Settings(ctx)
	if len(icp.Industries) == 0 {
		s.Reason = "ICP has no industries"
		s.Result = s.Reason
		a.logEvent(ctx, "discovery", s.Reason, false)
		return s, nil // keep the queued job for when setup is finished
	}
	if a.Search == nil {
		s.Reason = "discovery: no search provider configured"
		a.logEvent(ctx, "discovery", s.Reason, false)
		return s, nil // keep the queued job for when a key is added
	}
	excludeWords := icp.Exclude
	if len(excludeWords) == 0 {
		excludeWords = []string{"agency", "staffing", "directory", "listicle"}
	}
	queries := buildQueries(icp.Industries, icp.Geo, 6)
	kept, dropped := 0, 0
	for _, q := range queries {
		results, err := a.Search.Search(ctx, q)
		if err != nil {
			a.logEvent(ctx, "discovery", "search failed: "+err.Error(), false)
			continue
		}
		for _, r := range results {
			d, ok := domain.NormalizeDomain(r.Link)
			if !ok {
				dropped++
				continue
			}
			if reason := exclusionReason(r.Title, d, excludeWords); reason != "" {
				if _, _, err := a.Store.UpsertCompany(ctx, d, cleanTitle(r.Title), "excluded"); err == nil {
					c, _ := a.Store.CompanyByDomain(ctx, d)
					_ = a.Store.SetCompanyStatus(ctx, c.ID, "excluded", reason)
				}
				dropped++
				continue
			}
			c, created, err := a.Store.UpsertCompany(ctx, d, cleanTitle(r.Title), "new")
			if err == nil && created {
				_ = c
				kept++
			}
		}
	}
	// Paid SERP signal: when DataForSEO is configured, add the top domains for
	// the ICP's first industry query. Failures never block discovery.
	if a.Ranks != nil && a.Ranks.Available() {
		keyword := "best " + strings.ToLower(strings.TrimSpace(icp.Industries[0])) + " software"
		if results, err := a.Ranks.OrganicSERP(ctx, keyword, "", ""); err == nil {
			for _, r := range results {
				d, ok := domain.NormalizeDomain(r.URL)
				if !ok || exclusionReason(r.Title, d, excludeWords) != "" {
					continue
				}
				if _, created, err := a.Store.UpsertCompany(ctx, d, cleanTitle(r.Title), "new"); err == nil && created {
					kept++
				}
			}
		}
	}
	a.Store.SetSetting(ctx, "last_discover", a.now().Format("2006-01-02T15:04:05Z07:00"))
	a.Store.RetireJobs(ctx, "discover")
	a.Store.AddUsage(ctx, "serper", "", 0, 0, 0)
	a.logEvent(ctx, "discovery", fmt.Sprintf("ICP search · %d companies kept · %d dropped", kept, dropped), false)
	s.Result = fmt.Sprintf("%d kept, %d dropped", kept, dropped)
	return s, nil
}

func buildQueries(industries, geos []string, limit int) []string {
	if len(geos) == 0 {
		geos = []string{""}
	}
	var out []string
	for _, industry := range industries {
		for _, geo := range geos {
			q := "top " + strings.TrimSpace(industry) + " companies"
			if strings.TrimSpace(geo) != "" {
				q += " in " + strings.TrimSpace(geo)
			}
			out = append(out, q)
			if len(out) >= limit {
				return out
			}
		}
	}
	return out
}

func exclusionReason(title, d string, words []string) string {
	haystack := strings.ToLower(title + " " + d)
	for _, w := range words {
		w = strings.ToLower(strings.TrimSpace(w))
		if w == "" {
			continue
		}
		if strings.Contains(haystack, w) {
			return w
		}
	}
	for _, junk := range []string{"staffing", "recruiting", "directory", "agency"} {
		if strings.Contains(strings.ToLower(title), junk) {
			return junk
		}
	}
	return ""
}

func cleanTitle(title string) string {
	title = strings.TrimSpace(title)
	for _, sep := range []string{" | ", " — ", " - ", " – "} {
		if i := strings.Index(title, sep); i > 2 {
			return strings.TrimSpace(title[:i])
		}
	}
	return title
}
