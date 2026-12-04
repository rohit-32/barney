package api

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"log/slog"
	"mime"
	"net/http"
	"os"
	"path"
	"strings"
	"time"

	"github.com/labstack/echo/v5"
	"github.com/labstack/echo/v5/middleware"

	"github.com/oc-products/barney/internal/agent"
	"github.com/oc-products/barney/internal/domain"
	"github.com/oc-products/barney/internal/enrich"
	"github.com/oc-products/barney/internal/llm"
	"github.com/oc-products/barney/internal/mail"
	"github.com/oc-products/barney/internal/store"
	"github.com/oc-products/barney/web"
)

// Server holds the dependencies every handler needs. Providers are interfaces
// so the API boots without keys.
type Server struct {
	Log     *slog.Logger
	Store   *store.Store
	Agent   *agent.Agent
	LLM     llm.Client
	Mail    *mail.Service
	Enrich  *enrich.Client
	HTTP    *http.Client
	Trigger func()
	Now     func() time.Time
}

// New builds the HTTP surface: the embedded React dashboard and tracker on /,
// and the JSON API under /api/v1.
func New(log *slog.Logger, st *store.Store, ag *agent.Agent, mailSvc *mail.Service, model llm.Client, enrichClient *enrich.Client, trigger func()) *echo.Echo {
	if log == nil {
		log = slog.Default()
	}
	s := &Server{
		Log: log, Store: st, Agent: ag, LLM: model, Mail: mailSvc, Enrich: enrichClient,
		HTTP: agent.SafeClient(), Trigger: trigger,
		Now: func() time.Time { return time.Now().UTC() },
	}
	e := echo.New()
	e.Use(
		middleware.Recover(),
		middleware.RequestID(),
		middleware.RequestLogger(),
		middleware.BodyLimit(2<<20),
		middleware.CORSWithConfig(middleware.CORSConfig{AllowOrigins: []string{"*"}}),
	)

	e.GET("/healthz", func(c *echo.Context) error {
		return c.JSON(http.StatusOK, map[string]any{"ok": true, "service": "barney"})
	})

	indexHTML, indexErr := web.Dist.ReadFile("dist/index.html")
	if indexErr != nil {
		log.Error("dashboard build missing — run make ui", "error", indexErr)
	}
	e.GET("/", func(c *echo.Context) error {
		if indexErr != nil {
			return c.String(http.StatusInternalServerError, "dashboard build missing: run make ui")
		}
		c.Response().Header().Set("Cache-Control", "no-cache")
		return c.Blob(http.StatusOK, "text/html; charset=utf-8", indexHTML)
	})
	e.GET("/assets/*", func(c *echo.Context) error {
		name := "dist/" + strings.TrimPrefix(c.Request().URL.Path, "/")
		body, err := web.Dist.ReadFile(name)
		if err != nil {
			return c.NoContent(http.StatusNotFound)
		}
		contentType := mime.TypeByExtension(path.Ext(name))
		if contentType == "" {
			contentType = "application/octet-stream"
		}
		c.Response().Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		return c.Blob(http.StatusOK, contentType, body)
	})
	g := e.Group("/api/v1")
	g.GET("/ui/state", s.handleState)
	g.POST("/setup/analyse", s.handleAnalyse)
	g.POST("/setup/apply", s.handleApply)
	g.POST("/setup/complete", s.handleComplete)
	g.POST("/discover", s.handleDiscover)
	g.POST("/companies/import", s.handleImport)
	g.POST("/projects", s.handleNewProject)
	g.POST("/mailboxes", s.handleAddMailbox)
	g.POST("/mailboxes/:id/test", s.handleTestMailbox)
	g.POST("/campaigns/enroll", s.handleEnroll)
	g.PATCH("/campaigns/:id", s.handleCampaignStatus)
	g.POST("/outbox/approve", s.handleBulkApprove)
	g.POST("/outbox/reject", s.handleBulkReject)
	g.POST("/outbox/:id/approve", s.handleApprove)
	g.POST("/outbox/:id/reject", s.handleReject)
	g.PATCH("/outbox/:id", s.handleEditDraft)
	g.POST("/conversations/:id/snooze", s.handleSnooze)
	g.POST("/suppressions", s.handleSuppression)
	g.PATCH("/signals/:code", s.handleSignal)
	g.POST("/integrations/:name/test", s.handleTestIntegration)
	g.POST("/integrations/:name", s.handleSetIntegration)
	g.PUT("/pause", s.handlePause)
	g.POST("/backup", s.handleBackup)
	g.GET("/export", s.handleExport)
	return e
}

func (s *Server) now() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}

func (s *Server) env(key string) string { return strings.TrimSpace(os.Getenv(key)) }

type apiError struct {
	Error string `json:"error"`
}

func bad(c *echo.Context, code int, msg string) error {
	return c.JSON(code, apiError{Error: msg})
}

func (s *Server) trigger(ctx context.Context) {
	if s.Trigger == nil {
		return
	}
	go s.Trigger()
}

func (s *Server) handleState(c *echo.Context) error {
	st, err := s.buildState(c.Request().Context())
	if err != nil {
		return bad(c, http.StatusInternalServerError, err.Error())
	}
	return c.JSON(http.StatusOK, st)
}

// ---------------------------------------------------------------- setup

type analyseRequest struct {
	Domain string `json:"domain"`
}

func (s *Server) handleAnalyse(c *echo.Context) error {
	var req analyseRequest
	if err := c.Bind(&req); err != nil {
		return bad(c, http.StatusBadRequest, "invalid json")
	}
	if _, err := s.analyse(c.Request().Context(), req.Domain); err != nil {
		return bad(c, http.StatusBadRequest, err.Error())
	}
	return c.JSON(http.StatusOK, map[string]any{"ok": true})
}

// draftSite is the result of reading a homepage.
type draftSite struct {
	Domain  string
	Name    string
	ICP     store.ICP
	Offers  []store.Offer
	Product string
}

func (s *Server) analyse(ctx context.Context, rawDomain string) (draftSite, error) {
	d, ok := domain.NormalizeDomain(rawDomain)
	if !ok {
		return draftSite{}, fmt.Errorf("not a usable domain: %q", rawDomain)
	}
	html := ""
	if page, _, err := agent.FetchPublic(ctx, s.HTTP, "https://"+d); err == nil {
		html = page
	}
	facts := agent.SiteFactsFromHTML(html)
	draft := s.deterministicDraft(d, facts)
	if s.LLM != nil {
		if refined, ok := s.modelDraft(ctx, draft, facts); ok {
			draft = refined
		}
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

func (s *Server) deterministicDraft(d string, facts agent.SiteFacts) draftSite {
	name := firstNonEmpty(facts.Name, titleFromDomain(d))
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
	return draftSite{Domain: d, Name: name, ICP: icp, Offers: offers, Product: product}
}

func (s *Server) modelDraft(ctx context.Context, base draftSite, facts agent.SiteFacts) (draftSite, bool) {
	prompt := fmt.Sprintf(`Site: %s
Detected tech: %s
Description: %s

Draft the ICP and three offers for cold outreach. Return JSON only:
{"icp":{"industries":[],"size":"","titles":[],"geo":[],"triggers":[],"exclude":[]},
 "offers":[{"name":"","angle":"","signal":"","proof":"","cta":""}],
 "product_text":""}`,
		base.Domain, strings.Join(facts.Tech, ", "), facts.Description)
	raw, err := s.LLM.Complete(ctx, "You are a B2B outbound strategist. Be concrete, never invent proof.", prompt)
	if err != nil {
		return base, false
	}
	var parsed struct {
		ICP     store.ICP     `json:"icp"`
		Offers  []store.Offer `json:"offers"`
		Product string        `json:"product_text"`
	}
	if err := json.Unmarshal([]byte(llm.JSON(raw)), &parsed); err != nil {
		return base, false
	}
	icp := parsed.ICP
	if len(icp.Industries) == 0 || len(icp.Titles) == 0 || len(icp.Exclude) == 0 {
		return base, false
	}
	offers := parsed.Offers
	if len(offers) == 0 {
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
	return draftSite{Domain: base.Domain, Name: base.Name, ICP: icp, Offers: offers, Product: product}, true
}

type applyRequest struct {
	Domain      string        `json:"domain"`
	ICP         store.ICP     `json:"icp"`
	Offers      []store.Offer `json:"offers"`
	ProductText string        `json:"product_text"`
}

func (s *Server) handleApply(c *echo.Context) error {
	var req applyRequest
	if err := c.Bind(&req); err != nil {
		return bad(c, http.StatusBadRequest, "invalid json")
	}
	ctx := c.Request().Context()
	d, ok := domain.NormalizeDomain(firstNonEmpty(req.Domain, currentDomain(ctx, s)))
	if !ok {
		return bad(c, http.StatusBadRequest, "domain required")
	}
	if len(req.ICP.Industries) == 0 {
		return bad(c, http.StatusBadRequest, "ICP needs at least one industry")
	}
	for i := range req.Offers {
		if req.Offers[i].ID == "" {
			req.Offers[i].ID = fmt.Sprintf("of%d", i+1)
		}
	}
	_ = s.Store.SaveProject(ctx, projectName(ctx, s, d), d)
	_ = s.Store.SetSetting(ctx, "icp", req.ICP)
	_ = s.Store.SetSetting(ctx, "offers", req.Offers)
	_ = s.Store.SetSetting(ctx, "product", req.ProductText)
	_ = s.Store.SetSetting(ctx, "setup", store.Setup{Step: 2, Domain: d, Completed: false})
	for _, o := range req.Offers {
		if !o.On {
			continue
		}
		if _, err := s.Store.TemplateForOffer(ctx, o.ID); err == nil {
			continue
		}
		sig := signalFromOffer(o)
		steps := agent.FallbackSequence(agent.WriteInput{Offer: o, Signal: sig})
		_, _ = s.Store.InsertTemplate(ctx, o.Name, o.ID, steps)
	}
	s.Store.AddEvent(ctx, "setup", "ICP and offers applied", false)
	return c.JSON(http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleComplete(c *echo.Context) error {
	ctx := c.Request().Context()
	setup := store.Setup{}
	_ = s.Store.GetSetting(ctx, "setup", &setup)
	setup.Step = 3
	setup.Completed = true
	if err := s.Store.SetSetting(ctx, "setup", setup); err != nil {
		return bad(c, http.StatusInternalServerError, err.Error())
	}
	s.Store.AddEvent(ctx, "setup", "setup complete", false)
	return c.JSON(http.StatusOK, map[string]any{"ok": true})
}

func currentDomain(ctx context.Context, s *Server) string {
	p, err := s.Store.ActiveProject(ctx)
	if err != nil {
		return ""
	}
	return p.Domain
}

func projectName(ctx context.Context, s *Server, fallback string) string {
	if p, err := s.Store.ActiveProject(ctx); err == nil && p.Name != "" {
		return p.Name
	}
	return titleFromDomain(fallback)
}

func titleFromDomain(d string) string {
	base := strings.Split(d, ".")[0]
	if base == "" {
		return d
	}
	return strings.ToUpper(base[:1]) + base[1:]
}

func signalFromOffer(o store.Offer) store.Observation {
	code, value, _ := strings.Cut(o.Signal, "—")
	code = strings.TrimSpace(code)
	if code == "" {
		code = "TECH_STACK"
	}
	return store.Observation{Code: code, Value: strings.TrimSpace(value)}
}

// ------------------------------------------------------------ discovery

func (s *Server) handleDiscover(c *echo.Context) error {
	ctx := c.Request().Context()
	job, err := s.Store.EnqueueJob(ctx, "discover", "", s.now())
	if err == store.ErrJobExists {
		return bad(c, http.StatusConflict, "discovery already queued")
	}
	if err != nil {
		return bad(c, http.StatusInternalServerError, err.Error())
	}
	s.Store.AddEvent(ctx, "discovery", "discovery queued", false)
	s.trigger(ctx)
	return c.JSON(http.StatusAccepted, map[string]any{"ok": true, "job": job.ID})
}

type importRequest struct {
	Text string `json:"text"`
}

func (s *Server) handleImport(c *echo.Context) error {
	var req importRequest
	if err := c.Bind(&req); err != nil {
		return bad(c, http.StatusBadRequest, "invalid json")
	}
	ctx := c.Request().Context()
	imported, skipped := 0, 0
	for _, line := range strings.FieldsFunc(req.Text, func(r rune) bool { return r == '\n' || r == ',' || r == ';' || r == '\t' }) {
		d, ok := domain.NormalizeDomain(line)
		if !ok {
			skipped++
			continue
		}
		_, created, err := s.Store.UpsertCompany(ctx, d, titleFromDomain(d), "new")
		if err != nil || !created {
			skipped++
			continue
		}
		imported++
	}
	if imported > 0 {
		s.Store.AddEvent(ctx, "import", fmt.Sprintf("%d domains imported", imported), false)
		s.trigger(ctx)
	}
	return c.JSON(http.StatusOK, map[string]any{"imported": imported, "skipped": skipped})
}

type projectRequest struct {
	Name   string `json:"name"`
	Domain string `json:"domain"`
}

func (s *Server) handleNewProject(c *echo.Context) error {
	var req projectRequest
	if err := c.Bind(&req); err != nil {
		return bad(c, http.StatusBadRequest, "invalid json")
	}
	d, ok := domain.NormalizeDomain(req.Domain)
	if !ok {
		return bad(c, http.StatusBadRequest, "domain required")
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		name = titleFromDomain(d)
	}
	ctx := c.Request().Context()
	if _, err := s.Store.NewProject(ctx, name, d); err != nil {
		return bad(c, http.StatusInternalServerError, err.Error())
	}
	_, _ = s.analyse(ctx, d)
	return c.JSON(http.StatusOK, map[string]any{"ok": true})
}

// -------------------------------------------------------------- mailboxes

type mailboxRequest struct {
	Provider     string `json:"provider"`
	Email        string `json:"email"`
	DisplayName  string `json:"display_name"`
	Password     string `json:"password"`
	Username     string `json:"username"`
	Host         string `json:"host"`
	Port         int    `json:"port"`
	IMAPHost     string `json:"imap_host"`
	IMAPPort     int    `json:"imap_port"`
	RefreshToken string `json:"refresh_token"`
	ClientID     string `json:"client_id"`
	ClientSecret string `json:"client_secret"`
	TenantID     string `json:"tenant_id"`
	DailyCap     int    `json:"daily_cap"`
	SendWindow   string `json:"send_window"`
	Timezone     string `json:"timezone"`
}

func (s *Server) handleAddMailbox(c *echo.Context) error {
	var req mailboxRequest
	if err := c.Bind(&req); err != nil {
		return bad(c, http.StatusBadRequest, "invalid json")
	}
	email := domain.NormalizeEmail(req.Email)
	if !domain.ValidEmail(email) {
		return bad(c, http.StatusBadRequest, "valid email required")
	}
	provider := strings.ToLower(strings.TrimSpace(req.Provider))
	if provider == "" {
		provider = "smtp"
	}
	cred := mail.Credential{
		Host: req.Host, Port: req.Port, Username: firstNonEmpty(req.Username, email), Password: req.Password,
		TLS:          req.Port == 465,
		IMAPHost:     req.IMAPHost,
		IMAPPort:     req.IMAPPort,
		RefreshToken: req.RefreshToken, ClientID: req.ClientID, ClientSecret: req.ClientSecret, TenantID: req.TenantID,
	}
	switch provider {
	case "gmail":
		if cred.Host == "" {
			cred.Host = "smtp.gmail.com"
		}
		if cred.Port == 0 {
			cred.Port = 587
		}
		if cred.IMAPHost == "" {
			cred.IMAPHost = "imap.gmail.com"
		}
		if cred.IMAPPort == 0 {
			cred.IMAPPort = 993
		}
	case "microsoft":
		cred = mail.Credential{RefreshToken: req.RefreshToken, ClientID: req.ClientID, ClientSecret: req.ClientSecret, TenantID: req.TenantID}
	case "mock":
	default:
		if cred.Host == "" {
			return bad(c, http.StatusBadRequest, "smtp host required")
		}
	}
	raw, err := mail.EncodeCredential(cred)
	if err != nil {
		return bad(c, http.StatusBadRequest, err.Error())
	}
	ctx := c.Request().Context()
	id := domain.NewID("mb")
	mb := store.Mailbox{
		ID: id, Provider: provider, Email: email, DisplayName: req.DisplayName,
		CredentialName: "mailbox:" + id, DailyCap: req.DailyCap,
		SendWindow: req.SendWindow, Timezone: req.Timezone, Status: "ok",
	}
	if provider != "mock" {
		probe := mb
		probe.CredentialName = "probe:" + id
		_ = s.Store.PutSecret(ctx, probe.CredentialName, raw)
		defer s.Store.DeleteSecret(ctx, probe.CredentialName)
		if err := s.Mail.Test(ctx, probe); err != nil {
			return bad(c, http.StatusBadRequest, "connection test failed: "+err.Error())
		}
	}
	_ = s.Store.PutSecret(ctx, mb.CredentialName, raw)
	if _, err := s.Store.InsertMailbox(ctx, mb); err != nil {
		return bad(c, http.StatusInternalServerError, err.Error())
	}
	s.Store.AddEvent(ctx, "mailbox", "mailbox added · "+email, false)
	return c.JSON(http.StatusCreated, map[string]any{"ok": true, "id": id})
}

func (s *Server) handleTestMailbox(c *echo.Context) error {
	ctx := c.Request().Context()
	mb, err := s.Store.MailboxByID(ctx, c.Param("id"))
	if err != nil {
		return bad(c, http.StatusNotFound, "mailbox not found")
	}
	if s.Mail == nil {
		return bad(c, http.StatusServiceUnavailable, "mail service unavailable")
	}
	if err := s.Mail.Test(ctx, mb); err != nil {
		_ = s.Store.UpdateMailboxStatus(ctx, mb.ID, "bad")
		return bad(c, http.StatusBadGateway, err.Error())
	}
	_ = s.Store.UpdateMailboxStatus(ctx, mb.ID, "ok")
	s.Store.AddEvent(ctx, "mailbox", mb.Email+" · SMTP and IMAP login ok", false)
	return c.JSON(http.StatusOK, map[string]any{"ok": true, "test": "smtp ok · imap ok"})
}

// --------------------------------------------------------------- campaigns

type enrollRequest struct {
	TemplateID string   `json:"template_id"`
	CompanyIDs []string `json:"company_ids"`
}

func (s *Server) handleEnroll(c *echo.Context) error {
	var req enrollRequest
	if err := c.Bind(&req); err != nil {
		return bad(c, http.StatusBadRequest, "invalid json")
	}
	ctx := c.Request().Context()
	tpl, err := s.Store.GetTemplate(ctx, req.TemplateID)
	if err != nil {
		req.TemplateID = s.Store.TemplateIDForCampaign(ctx, req.TemplateID)
		tpl, err = s.Store.GetTemplate(ctx, req.TemplateID)
	}
	if err != nil {
		return bad(c, http.StatusBadRequest, "template not found")
	}
	prospects, err := s.Store.VerifiedProspectsForCompanies(ctx, req.CompanyIDs)
	if err != nil {
		return bad(c, http.StatusInternalServerError, err.Error())
	}
	campaignID, err := s.Store.EnsureCampaign(ctx, tpl.ID)
	if err != nil {
		return bad(c, http.StatusInternalServerError, err.Error())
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
	s.Store.AddEvent(ctx, "enroll", fmt.Sprintf("%d companies enrolled · %d drafts", len(req.CompanyIDs), created), false)
	return c.JSON(http.StatusOK, map[string]any{"ok": true, "campaign_id": campaignID, "drafts": created})
}

type statusRequest struct {
	Status string `json:"status"`
}

func (s *Server) handleCampaignStatus(c *echo.Context) error {
	var req statusRequest
	if err := c.Bind(&req); err != nil {
		return bad(c, http.StatusBadRequest, "invalid json")
	}
	status := strings.ToLower(strings.TrimSpace(req.Status))
	switch status {
	case "on", "active", "running":
		status = "active"
	case "off", "paused", "pause":
		status = "paused"
	default:
		return bad(c, http.StatusBadRequest, "status must be active or paused")
	}
	if err := s.Store.SetCampaignStatus(c.Request().Context(), c.Param("id"), status); err != nil {
		return bad(c, http.StatusInternalServerError, err.Error())
	}
	return c.JSON(http.StatusOK, map[string]any{"ok": true})
}

// ------------------------------------------------------------------ outbox

func (s *Server) handleApprove(c *echo.Context) error {
	ctx := c.Request().Context()
	if err := s.Store.ApproveOutbox(ctx, c.Param("id")); err != nil {
		return bad(c, http.StatusConflict, err.Error())
	}
	s.Store.AddEvent(ctx, "approve", "draft approved · queued for the send window", false)
	return c.JSON(http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleReject(c *echo.Context) error {
	ctx := c.Request().Context()
	if err := s.Store.RejectOutbox(ctx, c.Param("id")); err != nil {
		return bad(c, http.StatusConflict, err.Error())
	}
	s.Store.AddEvent(ctx, "reject", "draft rejected · reason recorded", false)
	return c.JSON(http.StatusOK, map[string]any{"ok": true})
}

type bulkApproveRequest struct {
	CampaignID string `json:"campaign_id"`
}

func (s *Server) handleBulkApprove(c *echo.Context) error {
	var req bulkApproveRequest
	_ = c.Bind(&req)
	n, err := s.Store.BulkApprove(c.Request().Context(), req.CampaignID)
	if err != nil {
		return bad(c, http.StatusInternalServerError, err.Error())
	}
	s.Store.AddEvent(c.Request().Context(), "approve", fmt.Sprintf("%d drafts approved", n), false)
	return c.JSON(http.StatusOK, map[string]any{"ok": true, "approved": n})
}

type bulkRejectRequest struct {
	IDs []string `json:"ids"`
}

func (s *Server) handleBulkReject(c *echo.Context) error {
	var req bulkRejectRequest
	if err := c.Bind(&req); err != nil {
		return bad(c, http.StatusBadRequest, "invalid json")
	}
	n, err := s.Store.BulkReject(c.Request().Context(), req.IDs)
	if err != nil {
		return bad(c, http.StatusInternalServerError, err.Error())
	}
	s.Store.AddEvent(c.Request().Context(), "reject", fmt.Sprintf("%d drafts rejected", n), false)
	return c.JSON(http.StatusOK, map[string]any{"ok": true, "rejected": n})
}

type editDraftRequest struct {
	Subject string `json:"subject"`
	Body    string `json:"body"`
}

func (s *Server) handleEditDraft(c *echo.Context) error {
	var req editDraftRequest
	if err := c.Bind(&req); err != nil {
		return bad(c, http.StatusBadRequest, "invalid json")
	}
	ctx := c.Request().Context()
	row, err := s.Store.OutboxRow(ctx, c.Param("id"))
	if err != nil {
		return bad(c, http.StatusNotFound, "draft not found")
	}
	if req.Subject != "" {
		row.Subject = req.Subject
	}
	if req.Body != "" {
		row.Body = req.Body
	}
	if err := s.Store.EditDraft(ctx, row.ID, row.Subject, row.Body); err != nil {
		return bad(c, http.StatusConflict, err.Error())
	}
	return c.JSON(http.StatusOK, map[string]any{"ok": true})
}

// ----------------------------------------------------------- conversations

type snoozeRequest struct {
	Days int `json:"days"`
}

func (s *Server) handleSnooze(c *echo.Context) error {
	var req snoozeRequest
	if err := c.Bind(&req); err != nil {
		return bad(c, http.StatusBadRequest, "invalid json")
	}
	if req.Days <= 0 {
		req.Days = 90
	}
	ctx := c.Request().Context()
	until := s.now().AddDate(0, 0, req.Days)
	if err := s.Store.SnoozeConversation(ctx, c.Param("id"), until, "snoozed"); err != nil {
		return bad(c, http.StatusInternalServerError, err.Error())
	}
	s.Store.AddEvent(ctx, "snooze", fmt.Sprintf("conversation snoozed %d days", req.Days), false)
	return c.JSON(http.StatusOK, map[string]any{"ok": true})
}

type suppressionRequest struct {
	Value          string `json:"value"`
	Kind           string `json:"kind"`
	Reason         string `json:"reason"`
	ConversationID string `json:"conversation_id"`
}

func (s *Server) handleSuppression(c *echo.Context) error {
	var req suppressionRequest
	if err := c.Bind(&req); err != nil {
		return bad(c, http.StatusBadRequest, "invalid json")
	}
	ctx := c.Request().Context()
	if err := s.Store.AddSuppression(ctx, req.Value, req.Kind, req.Reason, "manual"); err != nil {
		return bad(c, http.StatusBadRequest, err.Error())
	}
	if req.ConversationID != "" {
		if conv, err := s.Store.ConversationByID(ctx, req.ConversationID); err == nil {
			_, _ = s.Store.CancelPendingSteps(ctx, conv.CompanyID)
			_ = s.Store.SetConversationStatus(ctx, conv.ID, "closed")
			if p, err := s.Store.ProspectByID(ctx, conv.ProspectID); err == nil {
				if d := domain.DomainOf(p.Email); d != "" {
					_ = s.Store.AddSuppression(ctx, d, "domain", firstNonEmpty(req.Reason, "opt-out"), "manual")
				}
			}
		}
	}
	s.Store.AddEvent(ctx, "suppress", req.Value+" suppressed", false)
	return c.JSON(http.StatusOK, map[string]any{"ok": true})
}

// ---------------------------------------------------------------- signals

func (s *Server) handleSignal(c *echo.Context) error {
	var req statusRequest
	if err := c.Bind(&req); err != nil {
		return bad(c, http.StatusBadRequest, "invalid json")
	}
	ctx := c.Request().Context()
	code := strings.ToUpper(c.Param("code"))
	status := strings.ToLower(strings.TrimSpace(req.Status))
	if status != "confirmed" && status != "proposed" {
		return bad(c, http.StatusBadRequest, "status must be confirmed or proposed")
	}
	known := false
	for _, sig := range signalCatalog {
		if sig.Code == code {
			known = true
			break
		}
	}
	if !known {
		return bad(c, http.StatusNotFound, "unknown signal")
	}
	overrides := map[string]string{}
	_ = s.Store.GetSetting(ctx, "signals", &overrides)
	overrides[code] = status
	if err := s.Store.SetSetting(ctx, "signals", overrides); err != nil {
		return bad(c, http.StatusInternalServerError, err.Error())
	}
	return c.JSON(http.StatusOK, map[string]any{"ok": true})
}

// ----------------------------------------------------------- integrations

type integrationRequest struct {
	Value string `json:"value"`
}

func (s *Server) handleSetIntegration(c *echo.Context) error {
	var req integrationRequest
	if err := c.Bind(&req); err != nil {
		return bad(c, http.StatusBadRequest, "invalid json")
	}
	if strings.TrimSpace(req.Value) == "" {
		return bad(c, http.StatusBadRequest, "key required")
	}
	ctx := c.Request().Context()
	name := strings.ToUpper(c.Param("name"))
	if err := s.Store.PutSecret(ctx, name, req.Value); err != nil {
		return bad(c, http.StatusInternalServerError, err.Error())
	}
	s.Store.AddEvent(ctx, "integration", name+" stored encrypted", false)
	return c.JSON(http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleTestIntegration(c *echo.Context) error {
	ctx := c.Request().Context()
	name := strings.ToUpper(c.Param("name"))
	key := s.Store.EnvOrSecret(ctx, name)
	if key == "" {
		return bad(c, http.StatusBadRequest, name+" is not set")
	}
	result, err := s.testIntegration(ctx, name, key)
	tests := map[string]string{}
	_ = s.Store.GetSetting(ctx, "integration_tests", &tests)
	if err != nil {
		tests[name] = "failed"
		_ = s.Store.SetSetting(ctx, "integration_tests", tests)
		return bad(c, http.StatusBadGateway, err.Error())
	}
	tests[name] = result
	_ = s.Store.SetSetting(ctx, "integration_tests", tests)
	s.Store.AddEvent(ctx, "integration", name+": "+result, false)
	return c.JSON(http.StatusOK, map[string]any{"ok": true, "test": result})
}

func (s *Server) testIntegration(ctx context.Context, name, key string) (string, error) {
	switch name {
	case "SERPER_API_KEY":
		client := agent.NewSerper(key)
		if client == nil {
			return "", fmt.Errorf("serper: key rejected")
		}
		if _, err := client.Search(ctx, "test"); err != nil {
			return "", err
		}
		return "ok", nil
	case "ENRICH_API_KEY":
		client := enrich.New("", key, 0)
		balance, err := client.Balance(ctx)
		if err != nil {
			return "", err
		}
		s.Store.RecordBalance(ctx, balance)
		return fmt.Sprintf("ok, %.0f credits", balance), nil
	case "ANTHROPIC_API_KEY":
		body, _ := json.Marshal(map[string]any{
			"model": "claude-3-5-haiku-latest", "max_tokens": 1,
			"messages": []map[string]string{{"role": "user", "content": "ok"}},
		})
		req, _ := http.NewRequestWithContext(ctx, http.MethodPost, "https://api.anthropic.com/v1/messages", strings.NewReader(string(body)))
		req.Header.Set("x-api-key", key)
		req.Header.Set("anthropic-version", "2023-06-01")
		req.Header.Set("content-type", "application/json")
		res, err := s.HTTP.Do(req)
		if err != nil {
			return "", err
		}
		defer res.Body.Close()
		if res.StatusCode >= 300 {
			return "", fmt.Errorf("anthropic: %d", res.StatusCode)
		}
		return "ok", nil
	case "OPENAI_API_KEY", "COMMANDCODE_API_KEY":
		base := "https://api.openai.com/v1"
		if name == "COMMANDCODE_API_KEY" {
			base = firstNonEmpty(s.env("COMMANDCODE_BASE_URL"), "https://api.commandcode.ai/v1")
		}
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(base, "/")+"/models", nil)
		req.Header.Set("authorization", "Bearer "+key)
		res, err := s.HTTP.Do(req)
		if err != nil {
			return "", err
		}
		defer res.Body.Close()
		if res.StatusCode >= 300 {
			return "", fmt.Errorf("%s: %d", name, res.StatusCode)
		}
		return "ok", nil
	default:
		return "", fmt.Errorf("unknown integration %s", name)
	}
}

// ------------------------------------------------------------------ system

type pauseRequest struct {
	Paused bool   `json:"paused"`
	Reason string `json:"reason"`
}

func (s *Server) handlePause(c *echo.Context) error {
	var req pauseRequest
	if err := c.Bind(&req); err != nil {
		return bad(c, http.StatusBadRequest, "invalid json")
	}
	ctx := c.Request().Context()
	_, _, _, sending, _, _ := s.Store.Settings(ctx)
	sending.Paused = req.Paused
	sending.PauseReason = req.Reason
	if err := s.Store.SetSetting(ctx, "sending", sending); err != nil {
		return bad(c, http.StatusInternalServerError, err.Error())
	}
	if req.Paused {
		s.Store.AddEvent(ctx, "pause", "all work paused — nothing sends, nothing polls", true)
	} else {
		s.Store.AddEvent(ctx, "pause", "resumed", false)
	}
	return c.JSON(http.StatusOK, map[string]any{"ok": true, "paused": req.Paused})
}

func (s *Server) handleBackup(c *echo.Context) error {
	ctx := c.Request().Context()
	path, err := s.Store.Backup(ctx)
	if err != nil {
		return bad(c, http.StatusInternalServerError, err.Error())
	}
	s.Store.AddEvent(ctx, "backup", "backup written to "+path, false)
	return c.JSON(http.StatusOK, map[string]any{"ok": true, "path": path})
}

func (s *Server) handleExport(c *echo.Context) error {
	ctx := c.Request().Context()
	c.Response().Header().Set("Content-Type", "text/csv; charset=utf-8")
	c.Response().Header().Set("Content-Disposition", `attachment; filename="barney-export.csv"`)
	w := csv.NewWriter(c.Response())
	_ = w.Write([]string{"type", "company", "domain", "person", "title", "email", "status", "subject"})
	companies, _ := s.Store.ListCompanies(ctx)
	for _, co := range companies {
		_ = w.Write([]string{"company", co.Name, co.Domain, "", "", "", fmt.Sprint(co.Score), ""})
		prospects, _ := s.Store.ProspectsByCompany(ctx, co.ID)
		for _, p := range prospects {
			_ = w.Write([]string{"prospect", co.Name, co.Domain, p.Name, p.Title, p.Email, p.EmailStatus, ""})
		}
	}
	rows, _ := s.Store.OutboxForUI(ctx)
	for _, o := range rows {
		_ = w.Write([]string{"outbox", o.Company, "", o.ProspectName, "", o.Email, o.Status, o.Subject})
	}
	w.Flush()
	return w.Error()
}
