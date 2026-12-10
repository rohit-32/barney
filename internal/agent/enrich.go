package agent

import (
	"context"
	"errors"
	"fmt"

	"github.com/oc-products/barney/internal/domain"
	"github.com/oc-products/barney/internal/enrich"
	"github.com/oc-products/barney/internal/store"
)

// enrich resolves people and verifies addresses for profiled companies. A
// provider 402 or the per-run credit cap stops the run and records why.
func (a *Agent) enrich(ctx context.Context, s *State) (*State, error) {
	if !peopleAvailable(a.People) {
		s.Reason = "enrich: no provider configured"
		s.Result = s.Reason
		a.logEvent(ctx, "enrich", s.Reason, false)
		return s, nil
	}
	companies, err := a.Store.CompaniesByStatus(ctx, "profiled", 5)
	if err != nil {
		return s, err
	}
	peopleFound, verified := 0, 0
	for _, c := range companies {
		people, err := a.People.DomainSearch(ctx, []string{c.Domain}, 5)
		if err != nil {
			var insufficient *enrich.InsufficientCreditsError
			if errors.As(err, &insufficient) {
				msg := "insufficient credits — enrich stopped"
				a.logEvent(ctx, "enrich", msg, true)
				s.Reason = msg
				s.Result = msg
				return s, nil
			}
			if errors.Is(err, enrich.CreditCapError) {
				msg := fmt.Sprintf("run credit cap reached (%d)", a.MaxCredits)
				a.logEvent(ctx, "enrich", msg, false)
				s.Reason = msg
				s.Result = msg
				return s, nil
			}
			a.logEvent(ctx, "enrich", "domain search failed for "+c.Domain+": "+err.Error(), false)
			continue
		}
		for _, p := range people {
			email := domain.NormalizeEmail(p.Email)
			if !domain.ValidEmail(email) {
				continue
			}
			title := p.Title
			name := p.Name
			if title == "" {
				if profile, err := a.People.ReverseLookup(ctx, email); err == nil {
					title = firstNonEmptyStr(title, profile.Title)
					name = firstNonEmptyStr(name, profile.Name)
				}
			}
			score := ProspectScore(title, "unknown", c.Score)
			pr, created, err := a.Store.UpsertProspect(ctx, store.Prospect{
				CompanyID: c.ID, Name: name, Title: title, Email: email,
				LinkedIn: p.LinkedIn, Score: score, Status: "new", EmailStatus: "unknown",
			})
			if err != nil || !created {
				continue
			}
			peopleFound++
			v, err := a.People.Validate(ctx, email)
			if err != nil {
				var insufficient *enrich.InsufficientCreditsError
				if errors.As(err, &insufficient) || errors.Is(err, enrich.CreditCapError) {
					msg := "insufficient credits — enrich stopped"
					a.logEvent(ctx, "enrich", msg, true)
					s.Reason = msg
					s.Result = msg
					return s, nil
				}
				continue
			}
			emailStatus, status := enrich.VerifyStatus(v.Result, v.Status)
			_ = a.Store.UpdateProspectVerification(ctx, pr.ID, emailStatus, status, ProspectScore(title, emailStatus, c.Score))
			if emailStatus == "verified" {
				verified++
			}
		}
		_ = a.Store.SetCompanyStatus(ctx, c.ID, "enriched", "")
		a.logEvent(ctx, "enrich", fmt.Sprintf("%s · %d people", c.Domain, len(people)), false)
	}
	a.logEvent(ctx, "enrich", fmt.Sprintf("%d people found · %d verified", peopleFound, verified), false)
	s.Result = fmt.Sprintf("%d people, %d verified", peopleFound, verified)
	return s, nil
}
