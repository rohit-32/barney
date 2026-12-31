package agent

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/oc-products/barney/internal/domain"
	"github.com/oc-products/barney/internal/enrich"
	"github.com/oc-products/barney/internal/store"
)

// enrich resolves decision makers and verifies addresses for profiled
// companies. A provider 402 or the per-run credit cap stops the run.
func (a *Agent) enrich(ctx context.Context, s *State) (*State, error) {
	if !peopleAvailable(a.People) {
		s.Reason = "enrich: no provider configured"
		s.Result = s.Reason
		a.logEvent(ctx, "enrich", s.Reason, false)
		return s, nil
	}
	if r, ok := a.People.(interface{ ResetSpend() }); ok {
		r.ResetSpend()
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
			a.logEvent(ctx, "enrich", "enrichment failed for "+c.Domain+": "+err.Error(), false)
			continue
		}
		peopleFound += found
		verified += verifiedCompany
		_ = a.Store.SetCompanyStatus(ctx, c.ID, "enriched", "")
		a.logEvent(ctx, "enrich", fmt.Sprintf("%s · %d decision makers", c.Domain, found), false)
	}
	a.logEvent(ctx, "enrich", fmt.Sprintf("%d decision makers found · %d verified", peopleFound, verified), false)
	s.Result = fmt.Sprintf("%d decision makers, %d verified", peopleFound, verified)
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
	if r, ok := a.People.(interface{ ResetSpend() }); ok {
		r.ResetSpend()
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
		a.logEvent(ctx, "enrich", fmt.Sprintf("%s · +%d decision makers", c.Domain, found), false)
	}
	return found, verified, nil
}

// leadCandidate is one decision maker ready to be stored and verified.
type leadCandidate struct {
	Name     string
	Title    string
	Email    string
	LinkedIn string
}

// enrichCompany finds decision makers for one company and validates only
// those. Non-matching people are dropped before they are stored or paid for.
func (a *Agent) enrichCompany(ctx context.Context, c store.Company, limitPerDomain int) (found, verified int, err error) {
	icp, _, _, _, _, _ := a.Store.Settings(ctx)
	targets := decisionTitles(icp.Titles, c.Size)
	existing, err := a.Store.ProspectsByCompany(ctx, c.ID)
	if err != nil {
		return 0, 0, err
	}
	candidates, findErr := a.findDecisionMakers(ctx, c, targets, limitPerDomain, existing)
	for _, cand := range candidates {
		email := domain.NormalizeEmail(cand.Email)
		if !domain.ValidEmail(email) {
			continue
		}
		score := ProspectScore(cand.Title, "unknown", c.Score)
		pr, created, err := a.Store.UpsertProspect(ctx, store.Prospect{
			CompanyID: c.ID, Name: cand.Name, Title: cand.Title, Email: email,
			LinkedIn: cand.LinkedIn, Score: score, Status: "new", EmailStatus: "unknown",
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
		_ = a.Store.UpdateProspectVerification(ctx, pr.ID, emailStatus, status, ProspectScore(cand.Title, emailStatus, c.Score))
		if emailStatus == "verified" {
			verified++
		}
	}
	if findErr != nil {
		return found, verified, findErr
	}
	return found, verified, nil
}

// findDecisionMakers prefers the Lead Finder path, where title and seniority
// filters cost no email credits for people we will not contact. If that
// endpoint is absent or forbidden for this key, it falls back to a no-email
// domain search plus Email Finder for the matched titles only.
func (a *Agent) findDecisionMakers(ctx context.Context, c store.Company, targets []string, want int, existing []store.Prospect) ([]leadCandidate, error) {
	if want <= 0 {
		want = 5
	}
	want -= len(existing)
	if want <= 0 {
		want = 5
	}
	if want > 25 {
		want = 25 // provider Reveal accepts at most 25 leads per request
	}
	leads, err := a.searchDecisionMakers(ctx, c, targets, want, existing)
	if err == nil {
		return leads, nil
	}
	if !enrich.IsUnsupported(err) {
		return nil, err
	}
	return a.findDecisionMakersFallback(ctx, c, targets, want, existing)
}

func (a *Agent) searchDecisionMakers(ctx context.Context, c store.Company, targets []string, want int, existing []store.Prospect) ([]leadCandidate, error) {
	var picked []enrich.LeadFinderLead
	keywords := leadSearchKeywords(targets)
	levels := leadSearchLevels(targets)
	// Each returned result costs credits once the free tier is used up, so ask
	// for a small multiple of the people we need and never walk more than two
	// pages for one company.
	pageSize := want * 3
	if pageSize < 10 {
		pageSize = 10
	}
	if pageSize > 50 {
		pageSize = 50
	}
	for page := 1; page <= 2 && len(picked) < want; page++ {
		leads, hasMore, err := a.People.SearchLeads(ctx, enrich.LeadSearchQuery{
			Domains:       []string{c.Domain},
			Titles:        keywords,
			Levels:        levels,
			ExcludeTitles: leadSearchExcludeTitles(),
			Page:          page,
			PageSize:      pageSize,
		})
		if err != nil {
			return nil, err
		}
		for _, lead := range leads {
			if !titleMatches(lead.Title, targets) {
				continue
			}
			if knownProspect(existing, lead.Name, lead.LinkedIn) || pickedLead(picked, lead) {
				continue
			}
			picked = append(picked, lead)
			if len(picked) >= want {
				break
			}
		}
		if !hasMore || len(leads) == 0 {
			break
		}
	}
	if len(picked) == 0 {
		return nil, nil
	}
	ids := make([]string, 0, len(picked))
	for _, lead := range picked {
		if lead.ID != "" {
			ids = append(ids, lead.ID)
		}
	}
	emails, err := a.People.RevealEmails(ctx, ids)
	if err != nil {
		return nil, err
	}
	out := make([]leadCandidate, 0, len(picked))
	for _, lead := range picked {
		if email := emails[lead.ID]; email != "" {
			out = append(out, leadCandidate{Name: lead.Name, Title: lead.Title, Email: email, LinkedIn: lead.LinkedIn})
		}
	}
	return out, nil
}

func (a *Agent) findDecisionMakersFallback(ctx context.Context, c store.Company, targets []string, want int, existing []store.Prospect) ([]leadCandidate, error) {
	scan := want * 5
	if scan < 25 {
		scan = 25
	}
	if scan > 100 {
		scan = 100
	}
	people, err := a.People.DomainSearchNoEmail(ctx, []string{c.Domain}, scan)
	if err != nil {
		return nil, err
	}
	var matched []enrich.Person
	maxAttempts := want * 3
	for _, p := range people {
		if !titleMatches(p.Title, targets) {
			continue
		}
		if knownProspect(existing, p.Name, p.LinkedIn) || pickedPerson(matched, p) {
			continue
		}
		matched = append(matched, p)
		if len(matched) >= maxAttempts {
			break
		}
	}
	out := make([]leadCandidate, 0, want)
	attempts := 0
	for _, p := range matched {
		if len(out) >= want || attempts >= maxAttempts {
			break
		}
		first, last := splitName(p.Name)
		if first == "" || last == "" {
			continue
		}
		attempts++
		email, found, err := a.People.FindEmail(ctx, first, last, c.Domain)
		if err != nil {
			var insufficient *enrich.InsufficientCreditsError
			if errors.As(err, &insufficient) || errors.Is(err, enrich.CreditCapError) {
				return out, err
			}
			continue
		}
		if !found || email == "" {
			continue
		}
		out = append(out, leadCandidate{Name: p.Name, Title: p.Title, Email: email, LinkedIn: p.LinkedIn})
	}
	return out, nil
}

func knownProspect(existing []store.Prospect, name, linkedin string) bool {
	name = strings.ToLower(strings.TrimSpace(name))
	linkedin = strings.ToLower(strings.TrimSpace(linkedin))
	for _, p := range existing {
		if linkedin != "" && strings.ToLower(strings.TrimSpace(p.LinkedIn)) == linkedin {
			return true
		}
		if name != "" && strings.ToLower(strings.TrimSpace(p.Name)) == name {
			return true
		}
	}
	return false
}

func pickedLead(picked []enrich.LeadFinderLead, lead enrich.LeadFinderLead) bool {
	for _, p := range picked {
		if lead.ID != "" && p.ID == lead.ID {
			return true
		}
		if lead.LinkedIn != "" && strings.EqualFold(strings.TrimSpace(p.LinkedIn), strings.TrimSpace(lead.LinkedIn)) {
			return true
		}
	}
	return false
}

func pickedPerson(picked []enrich.Person, person enrich.Person) bool {
	for _, p := range picked {
		if person.LinkedIn != "" && strings.EqualFold(strings.TrimSpace(p.LinkedIn), strings.TrimSpace(person.LinkedIn)) {
			return true
		}
		if strings.EqualFold(strings.TrimSpace(p.Name), strings.TrimSpace(person.Name)) {
			return true
		}
	}
	return false
}

func splitName(name string) (first, last string) {
	fields := strings.Fields(strings.TrimSpace(name))
	if len(fields) < 2 {
		return "", ""
	}
	return fields[0], strings.Join(fields[1:], " ")
}
