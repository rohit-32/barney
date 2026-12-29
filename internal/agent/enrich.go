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
		existing, _ := a.Store.ProspectsByCompany(ctx, c.ID)
		found, verifiedCompany, err := a.enrichCompany(ctx, c, len(existing)+5)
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
		peopleFound += found
		verified += verifiedCompany
		_ = a.Store.SetCompanyStatus(ctx, c.ID, "enriched", "")
		a.logEvent(ctx, "enrich", fmt.Sprintf("%s · %d people", c.Domain, found), false)
	}
	a.logEvent(ctx, "enrich", fmt.Sprintf("%d people found · %d verified", peopleFound, verified), false)
	s.Result = fmt.Sprintf("%d people, %d verified", peopleFound, verified)
	return s, nil
}

// ErrCompanyNotFound lets the API distinguish a bad company id from a provider failure.
var ErrCompanyNotFound = errors.New("company not found")

// EnrichCompany runs Enrich for one company on demand. It asks for the rows
// already stored plus five more, so "Find another" can surface contacts beyond
// the first batch.
func (a *Agent) EnrichCompany(ctx context.Context, companyID string) (found, verified int, err error) {
	if !peopleAvailable(a.People) {
		return 0, 0, enrich.ErrNotConfigured
	}
	c, err := a.Store.CompanyByID(ctx, companyID)
	if err != nil {
		return 0, 0, ErrCompanyNotFound
	}
	existing, err := a.Store.ProspectsByCompany(ctx, companyID)
	if err != nil {
		return 0, 0, err
	}
	found, verified, err = a.enrichCompany(ctx, c, len(existing)+5)
	if err != nil {
		return found, verified, err
	}
	_ = a.Store.SetCompanyStatus(ctx, c.ID, "enriched", "")
	if found > 0 {
		a.logEvent(ctx, "enrich", fmt.Sprintf("%s · +%d people", c.Domain, found), false)
	}
	return found, verified, nil
}

// enrichCompany searches and validates people for one company, storing only
// new rows. Credit errors bubble up so the caller can stop the run.
func (a *Agent) enrichCompany(ctx context.Context, c store.Company, limitPerDomain int) (found, verified int, err error) {
	people, err := a.People.DomainSearch(ctx, []string{c.Domain}, limitPerDomain)
	if err != nil {
		return 0, 0, err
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
		found++
		v, err := a.People.Validate(ctx, email)
		if err != nil {
			var insufficient *enrich.InsufficientCreditsError
			if errors.As(err, &insufficient) || errors.Is(err, enrich.CreditCapError) {
				return found, verified, err
			}
			continue
		}
		emailStatus, status := enrich.VerifyStatus(v.Result, v.Status)
		_ = a.Store.UpdateProspectVerification(ctx, pr.ID, emailStatus, status, ProspectScore(title, emailStatus, c.Score))
		if emailStatus == "verified" {
			verified++
		}
	}
	return found, verified, nil
}
