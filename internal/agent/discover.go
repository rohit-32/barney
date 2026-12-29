package agent

import (
	"context"
	"fmt"
	"strings"

	"github.com/oc-products/barney/internal/domain"
	"github.com/oc-products/barney/internal/store"
)

// discover turns the ICP into searches, then keeps normalised, de-duped
// company domains. Directory and agency results are recorded as excluded so
// the dashboard can show why they never enter the pipeline.
func (a *Agent) discover(ctx context.Context, s *State) (*State, error) {
	icp, _, _, _, _, _ := a.Store.Settings(ctx)
	if len(icp.Industries) == 0 {
		s.Reason = "ICP has no industries"
		s.Result = s.Reason
		a.saveDiscoverProgress(ctx, store.DiscoveryProgress{Status: "queued", Message: s.Reason})
		a.noteOnce(ctx, "discovery", s.Reason)
		return s, nil // keep the queued job for when setup is finished
	}
	if !searcherAvailable(a.Search) {
		s.Reason = "discovery: no search provider configured"
		a.saveDiscoverProgress(ctx, store.DiscoveryProgress{Status: "queued", Message: s.Reason})
		a.noteOnce(ctx, "discovery", s.Reason)
		return s, nil // keep the queued job for when a key is added
	}
	// Claim the queued manual job only now that discovery can actually run.
	// The early returns above deliberately leave it pending and unclaimed, so
	// waiting for setup/a key burns no attempts. On the automatic path there
	// is no due job and JobID stays empty.
	job, claimed, err := a.Store.ClaimJob(ctx, ActionDiscover)
	if err != nil {
		return s, err
	}
	if claimed {
		s.JobID = job.ID
	}
	excludeWords := icp.Exclude
	if len(excludeWords) == 0 {
		excludeWords = []string{"agency", "staffing", "directory", "listicle"}
	}
	queries := buildQueries(icp.Industries, icp.Geo, 6)
	kept, dropped := 0, 0
	failedQueries := 0
	var firstSearchErr error
	progress := store.DiscoveryProgress{Status: "running", Total: len(queries)}
	a.saveDiscoverProgress(ctx, progress)
	for i, q := range queries {
		progress.Step = i + 1
		a.saveDiscoverProgress(ctx, progress)
		results, err := a.Search.Search(ctx, q)
		if err != nil {
			failedQueries++
			if firstSearchErr == nil {
				firstSearchErr = err
			}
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
		progress.Kept, progress.Dropped = kept, dropped
		a.saveDiscoverProgress(ctx, progress)
	}
	// Paid SERP signal: when DataForSEO is configured, add the top domains for
	// the ICP's first industry query. Failures never block discovery.
	if a.Ranks != nil && a.Ranks.Available() {
		progress.Message = "Adding paid rank results"
		a.saveDiscoverProgress(ctx, progress)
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
	// A run where every search failed is a failure, not an empty result:
	// finish the job with an error so it backs off and retries (or dead-
	// letters) instead of being retired as done and suppressing discovery
	// for six hours via last_discover. Partial failure still counts as a
	// successful run — the kept results are real.
	var runErr error
	if len(queries) > 0 && failedQueries == len(queries) {
		runErr = fmt.Errorf("all %d searches failed: %w", len(queries), firstSearchErr)
	}
	if s.JobID != "" {
		if err := a.Store.FinishJob(ctx, s.JobID, runErr); err != nil {
			a.logEvent(ctx, "discovery", "finish discovery job: "+err.Error(), false)
		}
	}
	if runErr != nil {
		progress.Status = "failed"
		if a.Store.HasActiveJob(ctx, "discover", "") {
			progress.Status = "retrying"
		}
		progress.Kept, progress.Dropped = kept, dropped
		progress.Message = runErr.Error()
		a.saveDiscoverProgress(ctx, progress)
		s.Reason = runErr.Error()
		s.Result = "discovery failed: " + runErr.Error()
		a.logEvent(ctx, "discovery", "discovery failed: "+runErr.Error(), true)
		return s, nil
	}
	a.Store.SetSetting(ctx, "last_discover", a.now().Format(store.TimeFormat))
	progress.Status = "done"
	progress.Kept, progress.Dropped = kept, dropped
	progress.Message = fmt.Sprintf("%d kept, %d dropped", kept, dropped)
	a.saveDiscoverProgress(ctx, progress)
	a.Store.AddUsage(ctx, "serper", "", 0, 0, 0)
	a.logEvent(ctx, "discovery", fmt.Sprintf("ICP search · %d companies kept · %d dropped", kept, dropped), false)
	s.Result = fmt.Sprintf("%d kept, %d dropped", kept, dropped)
	return s, nil
}

func (a *Agent) saveDiscoverProgress(ctx context.Context, p store.DiscoveryProgress) {
	p.UpdatedAt = a.now().Format(store.TimeFormat)
	_ = a.Store.SetSetting(ctx, store.DiscoverProgressKey, p)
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
