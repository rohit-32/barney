// Package service owns every write path. The REST handlers and the assistant
// both call these functions, so there is exactly one implementation of
// "apply ICP", "enroll", "create template" and friends.
package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/oc-products/barney/internal/agent"
	"github.com/oc-products/barney/internal/browser"
	"github.com/oc-products/barney/internal/domain"
	"github.com/oc-products/barney/internal/llm"
	"github.com/oc-products/barney/internal/store"
)

// Service holds the dependencies every write path needs. Providers are optional
// so the surface works with no keys.
type Service struct {
	Store   *store.Store
	LLM     llm.Client
	HTTP    *http.Client
	Browser browser.Renderer
	Log     *slog.Logger
	Trigger func()
	Now     func() time.Time
}

// New builds the service.
func New(st *store.Store, model llm.Client, log *slog.Logger) *Service {
	if log == nil {
		log = slog.Default()
	}
	return &Service{
		Store:   st,
		LLM:     model,
		HTTP:    agent.SafeClient(),
		Browser: browser.New(browser.ConfigFromEnv(), agent.SafeClient()),
		Log:     log,
		Now:     func() time.Time { return time.Now().UTC() },
	}
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}

// RestoreSetting writes a raw settings blob back (assistant undo).
func (s *Service) RestoreSetting(ctx context.Context, key, raw string) error {
	return s.Store.SetSettingsRaw(ctx, key, raw)
}

// RestoreTemplate rewrites a template from a previous snapshot (assistant undo).
func (s *Service) RestoreTemplate(ctx context.Context, id, name, offer string, steps []store.TemplateStep) error {
	return s.Store.UpdateTemplate(ctx, id, name, offer, steps)
}

// ---------------------------------------------------------------- setup

// DraftSite is the result of reading a homepage.
type DraftSite struct {
	Domain  string        `json:"domain"`
	Name    string        `json:"name"`
	ICP     store.ICP     `json:"icp"`
	Offers  []store.Offer `json:"offers"`
	Product string        `json:"product"`
}

// AnalyseSite reads a homepage, drafts ICP and offers with the model or the
// deterministic fallback, and persists them unless dryRun is set.
func (s *Service) AnalyseSite(ctx context.Context, rawDomain string, dryRun bool) (DraftSite, error) {
	d, ok := domain.NormalizeDomain(rawDomain)
	if !ok {
		return DraftSite{}, fmt.Errorf("not a usable domain: %q", rawDomain)
	}
	html := ""
	if s.Browser != nil && s.Browser.Available() {
		if page, err := s.Browser.Render(ctx, "https://"+d, browser.Options{Timeout: 25 * time.Second}); err == nil {
			html = page.HTML
		}
	}
	if html == "" {
		if page, _, err := agent.FetchPublic(ctx, s.HTTP, "https://"+d); err == nil {
			html = page
		}
	}
	facts := agent.SiteFactsFromHTML(html)
	draft := s.deterministicDraft(d, facts)
	if s.LLM != nil {
		if refined, ok := s.modelDraft(ctx, draft, facts); ok {
			draft = refined
		}
	}
	if dryRun {
		return draft, nil
	}
	if err := s.Store.SaveProject(ctx, draft.Name, d); err != nil {
		return draft, err
	}
	_ = s.Store.SetSetting(ctx, "icp", draft.ICP)
	_ = s.Store.SetSetting(ctx, "offers", draft.Offers)
	_ = s.Store.SetSetting(ctx, "product", draft.Product)
	_ = s.Store.SetSetting(ctx, "setup", store.Setup{Step: 1, Domain: d})
	s.Store.AddEvent(ctx, "setup", "site analysed · ICP and offers drafted", false)
	return draft, nil
}

// DeterministicDraft is exported for tests and for the assistant's fallback.
func (s *Service) DeterministicDraft(d string, facts agent.SiteFacts) DraftSite {
	return s.deterministicDraft(d, facts)
}

func (s *Service) deterministicDraft(d string, facts agent.SiteFacts) DraftSite {
	name := firstNonEmpty(facts.Name, TitleFromDomain(d))
	industries := []string{"B2B software"}
	if facts.AIBuilt {
		industries = []string{"AI-native startups", "SaaS"}
	} else if facts.Tech != nil {
		industries = []string{"SaaS", "software teams"}
	}
	triggers := facts.Tech
	if triggers == nil {
		triggers = []string{}
	}
	icp := store.ICP{
		Industries: industries,
		Size:       "10–200 employees",
		Titles:     []string{"CTO", "VP Engineering", "Head of Product", "Founder"},
		Geo:        []string{"United States", "United Kingdom", "Germany"},
		Triggers:   triggers,
		Exclude:    []string{"agencies", "staffing firms", "directories"},
	}
	offers := []store.Offer{
		{
			ID: "of1", Name: "Senior engineering capacity", On: true,
			Angle:  "A shipping team that does not need to hire to unblock the roadmap.",
			Signal: "HIRING_ROLE — an engineering role open for 30+ days",
			Proof:  "Two React/Next builds shipped this year, one stalled migration rescued.",
			CTA:    "30-minute call",
		},
		{
			ID: "of2", Name: "AI-built app risk review", On: true,
			Angle:  "A product built with an AI builder that works in the demo and not under load.",
			Signal: "TECH_STACK — AI builder artifacts, thin auth, no schema",
			Proof:  "Fixed-scope review: five risks, ranked, with the one fix that matters first.",
			CTA:    "Book the review",
		},
		{
			ID: "of3", Name: "Frontend and API hardening", On: true,
			Angle:  "A working product that needs the unglamorous work before the next customer.",
			Signal: "NO_SCHEMA_MARKUP — no structured data on a commercial site",
			Proof:  "One release moved from a three-week to a four-day cadence.",
			CTA:    "30-minute call",
		},
	}
	product := "senior engineering capacity, fixed scope"
	if facts.AIBuilt {
		product = "fixed-scope review of AI-built apps"
	}
	return DraftSite{Domain: d, Name: name, ICP: icp, Offers: offers, Product: product}
}

func (s *Service) modelDraft(ctx context.Context, base DraftSite, facts agent.SiteFacts) (DraftSite, bool) {
	prompt := fmt.Sprintf(`Site: %s
Detected tech: %s
Description: %s

Draft the ICP and three offers for cold outreach. Return JSON only, no prose:
{"icp":{"industries":[],"size":"","titles":[],"geo":[],"triggers":[],"exclude":[]},
 "offers":[{"name":"","angle":"","signal":"","proof":"","cta":""}],
 "product_text":""}

Hard limits: at most 3 industries, 2-4 titles, 3 geo, 4 triggers, 4 exclude.
Exactly 3 offers, each name under 6 words and each angle one sentence.
Set product_text to one short line describing what this company sells.`,
		base.Domain, strings.Join(facts.Tech, ", "), facts.Description)
	raw, err := s.LLM.Complete(ctx, "You are a B2B outbound strategist. Be concrete, never invent proof.", prompt)
	if err != nil {
		s.Log.Warn("draft: model call failed, using the generic fallback", "error", err)
		return base, false
	}
	var parsed struct {
		ICP     store.ICP     `json:"icp"`
		Offers  []store.Offer `json:"offers"`
		Product string        `json:"product_text"`
	}
	body := llm.JSON(raw)
	if err := json.Unmarshal([]byte(body), &parsed); err != nil {
		s.Log.Warn("draft: model reply is not the requested JSON, using the generic fallback", "error", err, "reply", truncateForLog(raw))
		return base, false
	}
	icp := parsed.ICP
	if len(icp.Industries) == 0 || len(icp.Titles) == 0 || len(icp.Exclude) == 0 {
		s.Log.Warn("draft: model ICP is incomplete, using the generic fallback",
			"industries", len(icp.Industries), "titles", len(icp.Titles), "exclude", len(icp.Exclude), "reply", truncateForLog(body))
		return base, false
	}
	offers := parsed.Offers
	if len(offers) == 0 {
		s.Log.Warn("draft: model returned no offers, using the generic fallback", "reply", truncateForLog(body))
		return base, false
	}
	for i := range offers {
		if offers[i].ID == "" {
			offers[i].ID = fmt.Sprintf("of%d", i+1)
		}
		offers[i].On = true
	}
	product := parsed.Product
	if product == "" {
		product = base.Product
	}
	return DraftSite{Domain: base.Domain, Name: base.Name, ICP: icp, Offers: offers, Product: product}, true
}

// truncateForLog keeps diagnostics readable without dumping a whole reply.
func truncateForLog(s string) string {
	s = strings.TrimSpace(s)
	if len(s) > 600 {
		return s[:600] + "…"
	}
	return s
}

// ApplyInput is the wizard's review screen.
type ApplyInput struct {
	Domain      string
	ICP         store.ICP
	Offers      []store.Offer
	ProductText string
}

// ApplyICP persists the reviewed ICP and offers and creates a placeholder
// sequence per enabled offer.
func (s *Service) ApplyICP(ctx context.Context, in ApplyInput) error {
	d, ok := domain.NormalizeDomain(firstNonEmpty(in.Domain, s.CurrentDomain(ctx)))
	if !ok {
		return errors.New("a usable domain is required")
	}
	if len(in.ICP.Industries) == 0 {
		return errors.New("ICP needs at least one industry")
	}
	offers := in.Offers
	for i := range offers {
		if offers[i].ID == "" {
			offers[i].ID = fmt.Sprintf("of%d", i+1)
		}
	}
	_ = s.Store.SaveProject(ctx, s.ProjectName(ctx, d), d)
	_ = s.Store.SetSetting(ctx, "icp", in.ICP)
	_ = s.Store.SetSetting(ctx, "offers", offers)
	_ = s.Store.SetSetting(ctx, "product", in.ProductText)
	_ = s.Store.SetSetting(ctx, "setup", store.Setup{Step: 2, Domain: d, Completed: false})
	for _, o := range offers {
		if !o.On {
			continue
		}
		if _, err := s.Store.TemplateForOffer(ctx, o.ID); err == nil {
			continue
		}
		steps := agent.FallbackSequence(agent.WriteInput{Offer: o, Signal: SignalFromOffer(o)})
		_, _ = s.Store.InsertTemplate(ctx, o.Name, o.ID, steps)
	}
	s.Store.AddEvent(ctx, "setup", "ICP and offers applied", false)
	return nil
}

// SetICP is the assistant's narrower write: the profile only.
func (s *Service) SetICP(ctx context.Context, icp store.ICP) error {
	if len(icp.Industries) == 0 {
		return errors.New("ICP needs at least one industry")
	}
	return s.Store.SetSetting(ctx, "icp", icp)
}

// SetProduct saves the one-line "what we sell" brief. It is what makes the
// writer describe the work instead of echoing the signal back.
func (s *Service) SetProduct(ctx context.Context, text string) error {
	return s.Store.SetSetting(ctx, "product", strings.TrimSpace(text))
}

// SetOffers replaces the offer list.
func (s *Service) SetOffers(ctx context.Context, offers []store.Offer) error {
	if len(offers) == 0 {
		return errors.New("at least one offer is required")
	}
	for i := range offers {
		if offers[i].ID == "" {
			offers[i].ID = fmt.Sprintf("of%d", i+1)
		}
	}
	for _, o := range offers {
		if !o.On {
			continue
		}
		if _, err := s.Store.TemplateForOffer(ctx, o.ID); err == nil {
			continue
		}
		_, _ = s.Store.InsertTemplate(ctx, o.Name, o.ID, agent.FallbackSequence(agent.WriteInput{Offer: o, Signal: SignalFromOffer(o)}))
	}
	return s.Store.SetSetting(ctx, "offers", offers)
}

// CompleteSetup marks the wizard finished.
func (s *Service) CompleteSetup(ctx context.Context) error {
	setup := store.Setup{}
	_ = s.Store.GetSetting(ctx, "setup", &setup)
	setup.Step = 3
	setup.Completed = true
	if err := s.Store.SetSetting(ctx, "setup", setup); err != nil {
		return err
	}
	s.Store.AddEvent(ctx, "setup", "setup complete", false)
	return nil
}

// SwitchProject makes another project active.
func (s *Service) SwitchProject(ctx context.Context, id string) (store.Project, error) {
	p, err := s.Store.SwitchProject(ctx, id)
	if err != nil {
		return p, err
	}
	s.Store.AddEvent(ctx, "project", "switched to "+p.Name, false)
	return p, nil
}

// CurrentDomain returns the active project domain.
func (s *Service) CurrentDomain(ctx context.Context) string {
	p, err := s.Store.ActiveProject(ctx)
	if err != nil {
		return ""
	}
	return p.Domain
}

// ProjectName keeps the existing name or derives one from the domain.
func (s *Service) ProjectName(ctx context.Context, fallback string) string {
	if p, err := s.Store.ActiveProject(ctx); err == nil && p.Name != "" {
		return p.Name
	}
	return TitleFromDomain(fallback)
}

// ------------------------------------------------------------ discovery

// Discover enqueues exactly one discovery job. A second call returns
// store.ErrJobExists.
func (s *Service) Discover(ctx context.Context) (store.Job, error) {
	job, err := s.Store.EnqueueJob(ctx, "discover", "", s.now())
	if err != nil {
		return job, err
	}
	_ = s.Store.SetSetting(ctx, store.DiscoverProgressKey, store.DiscoveryProgress{
		Status: "queued", Message: "Waiting for the worker", UpdatedAt: s.now().Format(store.TimeFormat),
	})
	s.Store.AddEvent(ctx, "discovery", "discovery queued", false)
	if s.Trigger != nil {
		go s.Trigger()
	}
	return job, nil
}

// ImportDomains inserts every usable domain and reports what it skipped.
func (s *Service) ImportDomains(ctx context.Context, text string) (imported, skipped int) {
	for _, line := range strings.FieldsFunc(text, func(r rune) bool { return r == '\n' || r == ',' || r == ';' || r == '\t' }) {
		d, ok := domain.NormalizeDomain(line)
		if !ok {
			skipped++
			continue
		}
		_, created, err := s.Store.UpsertCompany(ctx, d, TitleFromDomain(d), "new")
		if err != nil || !created {
			skipped++
			continue
		}
		imported++
	}
	if imported > 0 {
		s.Store.AddEvent(ctx, "import", fmt.Sprintf("%d domains imported", imported), false)
		if s.Trigger != nil {
			go s.Trigger()
		}
	}
	return imported, skipped
}

// NewProject creates and activates a project, then analyses its site.
func (s *Service) NewProject(ctx context.Context, name, domainName string) (store.Project, error) {
	d, ok := domain.NormalizeDomain(domainName)
	if !ok {
		return store.Project{}, errors.New("domain required")
	}
	if strings.TrimSpace(name) == "" {
		name = TitleFromDomain(d)
	}
	p, err := s.Store.NewProject(ctx, strings.TrimSpace(name), d)
	if err != nil {
		return p, err
	}
	_, _ = s.AnalyseSite(ctx, d, false)
	return p, nil
}

// ------------------------------------------------------------ campaigns

// EnrollResult reports what enrollment produced.
type EnrollResult struct {
	CampaignID string `json:"campaign_id"`
	Drafts     int    `json:"drafts"`
}

// Enroll writes the template's steps as drafts for every verified prospect in
// the given companies. Nothing is sent.
func (s *Service) Enroll(ctx context.Context, templateID string, companyIDs []string) (EnrollResult, error) {
	tpl, err := s.Store.GetTemplate(ctx, templateID)
	if err != nil {
		tpl, err = s.Store.GetTemplate(ctx, s.Store.TemplateIDForCampaign(ctx, templateID))
	}
	if err != nil {
		return EnrollResult{}, errors.New("template not found")
	}
	prospects, err := s.Store.VerifiedProspectsForCompanies(ctx, companyIDs)
	if err != nil {
		return EnrollResult{}, err
	}
	campaignID, err := s.Store.EnsureCampaign(ctx, tpl.ID)
	if err != nil {
		return EnrollResult{}, err
	}
	// Enrollment is the act that starts a sequence; a template with no drafts
	// stays paused so the dashboard never claims work that does not exist.
	if err := s.Store.SetCampaignStatus(ctx, campaignID, "active"); err != nil {
		return EnrollResult{}, err
	}
	now := s.now()
	created := 0
	companyCache := map[string]store.Company{}
	for _, p := range prospects {
		company, ok := companyCache[p.CompanyID]
		if !ok {
			company, _ = s.Store.CompanyByID(ctx, p.CompanyID)
			companyCache[p.CompanyID] = company
		}
		for i, step := range tpl.Steps {
			if i >= 3 {
				break
			}
			hours := step.DelayHours
			if i > 0 && hours <= 0 {
				hours = i * 72
			}
			_, ok, err := s.Store.InsertDraft(ctx, store.Draft{
				ProspectID: p.ID, CampaignID: campaignID, Step: i + 1,
				Subject: agent.RenderTags(step.Subject, p, company),
				Body:    agent.RenderTags(step.Body, p, company),
				Status:  "draft", SendAt: now.Add(time.Duration(hours) * time.Hour).Format(store.TimeFormat),
				Kind: "cold", Score: p.Score,
			})
			if err == nil && ok {
				created++
			}
		}
		_ = s.Store.MarkProspectStatus(ctx, p.ID, "queued")
	}
	s.Store.AddEvent(ctx, "enroll", fmt.Sprintf("%d companies enrolled · %d drafts", len(companyIDs), created), false)
	return EnrollResult{CampaignID: campaignID, Drafts: created}, nil
}

// SetCampaignStatus accepts "active"/"paused" (plus a few synonyms).
func (s *Service) SetCampaignStatus(ctx context.Context, id, status string) error {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "on", "active", "running":
		status = "active"
	case "off", "paused", "pause":
		status = "paused"
	default:
		return errors.New("status must be active or paused")
	}
	return s.Store.SetCampaignStatus(ctx, id, status)
}

// CreateTemplate stores a new sequence and returns its id.
func (s *Service) CreateTemplate(ctx context.Context, name, offer string, steps []store.TemplateStep) (string, error) {
	if strings.TrimSpace(name) == "" {
		return "", errors.New("template name required")
	}
	if len(steps) == 0 {
		return "", errors.New("at least one step required")
	}
	clean, err := normalizeSteps(steps)
	if err != nil {
		return "", err
	}
	return s.Store.InsertTemplate(ctx, strings.TrimSpace(name), offer, clean)
}

// UpdateTemplate edits a sequence in place. Nil fields are left alone.
func (s *Service) UpdateTemplate(ctx context.Context, id string, name, offer *string, on *bool, steps []store.TemplateStep) error {
	tpl, err := s.Store.GetTemplate(ctx, id)
	if err != nil {
		return errors.New("template not found")
	}
	if name != nil && strings.TrimSpace(*name) != "" {
		tpl.Name = strings.TrimSpace(*name)
	}
	if offer != nil {
		tpl.Offer = *offer
	}
	if steps != nil {
		clean, err := normalizeSteps(steps)
		if err != nil {
			return err
		}
		tpl.Steps = clean
	}
	if err := s.Store.UpdateTemplate(ctx, tpl.ID, tpl.Name, tpl.Offer, tpl.Steps); err != nil {
		return err
	}
	if on != nil {
		status := "paused"
		if *on {
			status = "active"
		}
		return s.Store.SetCampaignStatus(ctx, tpl.ID, status)
	}
	return nil
}

// DraftSteps is the assistant's model-backed or fallback sequence draft.
func (s *Service) DraftSteps(ctx context.Context, offer store.Offer, signal store.Observation) []store.TemplateStep {
	if s.LLM != nil {
		writer := agent.NewWriter(s.LLM)
		steps, err := writer.WriteSequence(ctx, agent.WriteInput{Offer: offer, Signal: signal})
		if err == nil && len(steps) > 0 {
			return steps
		}
	}
	return agent.FallbackSequence(agent.WriteInput{Offer: offer, Signal: signal})
}

func normalizeSteps(steps []store.TemplateStep) ([]store.TemplateStep, error) {
	out := make([]store.TemplateStep, 0, len(steps))
	for i, step := range steps {
		if strings.TrimSpace(step.Subject) == "" || strings.TrimSpace(step.Body) == "" {
			return nil, fmt.Errorf("step %d needs a subject and a body", i+1)
		}
		if step.DelayHours <= 0 && i > 0 {
			step.DelayHours = i * 72
		}
		if step.Delay == "" {
			step.Delay = fmt.Sprintf("Day %d", step.DelayHours/24)
		}
		out = append(out, step)
	}
	return out, nil
}

// --------------------------------------------------------------- outbox

// RejectDraft cancels a draft. The assistant may reject; it may never approve.
func (s *Service) RejectDraft(ctx context.Context, id string) error {
	if err := s.Store.RejectOutbox(ctx, id); err != nil {
		return err
	}
	s.Store.AddEvent(ctx, "reject", "draft rejected", false)
	return nil
}

// BulkReject cancels several drafts.
func (s *Service) BulkReject(ctx context.Context, ids []string) (int, error) {
	n, err := s.Store.BulkReject(ctx, ids)
	if err == nil && n > 0 {
		s.Store.AddEvent(ctx, "reject", fmt.Sprintf("%d drafts rejected", n), false)
	}
	return n, err
}

// EditDraft updates subject/body while the row is still pending.
func (s *Service) EditDraft(ctx context.Context, id, subject, body string) error {
	row, err := s.Store.OutboxRow(ctx, id)
	if err != nil {
		return errors.New("draft not found")
	}
	if subject != "" {
		row.Subject = subject
	}
	if body != "" {
		row.Body = body
	}
	return s.Store.EditDraft(ctx, row.ID, row.Subject, row.Body)
}

// ---------------------------------------------------------- conversations

// Snooze pushes a thread out by days.
func (s *Service) Snooze(ctx context.Context, id string, days int) error {
	if days <= 0 {
		days = 90
	}
	until := s.now().AddDate(0, 0, days)
	if err := s.Store.SnoozeConversation(ctx, id, until, "snoozed"); err != nil {
		return err
	}
	s.Store.AddEvent(ctx, "snooze", fmt.Sprintf("conversation snoozed %d days", days), false)
	return nil
}

// Suppress adds a do-not-contact entry, optionally closing its conversation
// and cancelling the company's pending steps.
func (s *Service) Suppress(ctx context.Context, value, kind, reason, conversationID string) error {
	if err := s.Store.AddSuppression(ctx, value, kind, reason, "manual"); err != nil {
		return err
	}
	if conversationID != "" {
		if conv, err := s.Store.ConversationByID(ctx, conversationID); err == nil {
			_, _ = s.Store.CancelPendingSteps(ctx, conv.CompanyID)
			_ = s.Store.SetConversationStatus(ctx, conv.ID, "closed")
			if p, err := s.Store.ProspectByID(ctx, conv.ProspectID); err == nil {
				if d := domain.DomainOf(p.Email); d != "" {
					_ = s.Store.AddSuppression(ctx, d, "domain", firstNonEmpty(reason, "opt-out"), "manual")
				}
			}
		}
	}
	s.Store.AddEvent(ctx, "suppress", value+" suppressed", false)
	return nil
}

// ---------------------------------------------------------------- signals

// SignalCodes lists the confirmable catalog codes.
var SignalCodes = []string{
	"TECH_STACK", "HIRING_ROLE", "FUNDING_ROUND", "NO_SCHEMA_MARKUP", "BLOG_STALE",
	"BLOCKS_AI_CRAWLERS", "AI_BUILT_APP", "INCUMBENT_AGENCY",
	"SERP_RANK", "MAPS_RANK", "REVIEW_RATING",
}

// SetSignal confirms or proposes a signal.
func (s *Service) SetSignal(ctx context.Context, code, status string) error {
	code = strings.ToUpper(strings.TrimSpace(code))
	status = strings.ToLower(strings.TrimSpace(status))
	if status != "confirmed" && status != "proposed" {
		return errors.New("status must be confirmed or proposed")
	}
	known := false
	for _, c := range SignalCodes {
		if c == code {
			known = true
			break
		}
	}
	if !known {
		return errors.New("unknown signal")
	}
	overrides := map[string]string{}
	_ = s.Store.GetSetting(ctx, "signals", &overrides)
	overrides[code] = status
	return s.Store.SetSetting(ctx, "signals", overrides)
}

// ----------------------------------------------------------------- system

// Pause flips the global kill switch.
func (s *Service) Pause(ctx context.Context, paused bool, reason string) error {
	_, _, _, sending, _, _ := s.Store.Settings(ctx)
	sending.Paused = paused
	sending.PauseReason = reason
	if err := s.Store.SetSetting(ctx, "sending", sending); err != nil {
		return err
	}
	if paused {
		s.Store.AddEvent(ctx, "pause", "all work paused — nothing sends, nothing polls", true)
	} else {
		s.Store.AddEvent(ctx, "pause", "resumed", false)
	}
	return nil
}

// SetSending replaces the guardrail block after validation.
func (s *Service) SetSending(ctx context.Context, sending store.Sending) error {
	if sending.DailySends < 0 || sending.PerCompanyDay < 0 || sending.MaxCredits < 0 {
		return errors.New("limits cannot be negative")
	}
	if sending.BounceKill < 0 || sending.BounceKill > 100 {
		return errors.New("bounce kill switch must be a percentage")
	}
	// Approval is not negotiable in v1: force it on regardless of input.
	sending.RequireApproval = true
	return s.Store.SetSetting(ctx, "sending", sending)
}

// Backup writes a snapshot and records it.
func (s *Service) Backup(ctx context.Context) (string, error) {
	path, err := s.Store.Backup(ctx)
	if err != nil {
		return "", err
	}
	s.Store.AddEvent(ctx, "backup", "backup written to "+path, false)
	return path, nil
}

// ----------------------------------------------------------------- helpers

// TitleFromDomain turns "acme.com" into "Acme".
func TitleFromDomain(d string) string {
	base := strings.Split(d, ".")[0]
	if base == "" {
		return d
	}
	return strings.ToUpper(base[:1]) + base[1:]
}

// SignalFromOffer parses "CODE — note" into an observation.
func SignalFromOffer(o store.Offer) store.Observation {
	code, value, _ := strings.Cut(o.Signal, "—")
	code = strings.TrimSpace(code)
	if code == "" {
		code = "TECH_STACK"
	}
	return store.Observation{Code: code, Value: strings.TrimSpace(value)}
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
