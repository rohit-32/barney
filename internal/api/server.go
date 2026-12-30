package api

import (
	"context"
	"database/sql"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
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
	"github.com/oc-products/barney/internal/assistant"
	"github.com/oc-products/barney/internal/auth"
	"github.com/oc-products/barney/internal/dataforseo"
	"github.com/oc-products/barney/internal/domain"
	"github.com/oc-products/barney/internal/enrich"
	"github.com/oc-products/barney/internal/llm"
	"github.com/oc-products/barney/internal/logs"
	"github.com/oc-products/barney/internal/mail"
	"github.com/oc-products/barney/internal/service"
	"github.com/oc-products/barney/internal/store"
	"github.com/oc-products/barney/web"
)

// Server holds the dependencies every handler needs. Providers are interfaces
// so the API boots without keys.
type Server struct {
	Log   *slog.Logger
	Store *store.Store
	Logs  *logs.Store
	Agent *agent.Agent
	Svc   *service.Service
	LLM   llm.Client
	Mail  *mail.Service
	// Enrich is the hot-swappable Enrich holder shared with the agent, so a
	// key saved in Settings applies without a restart.
	Enrich *enrich.Switch
	HTTP   *http.Client
	// RefreshProviders rebuilds the boot-time provider clients (Serper,
	// Enrich, DataForSEO) from the store after an integration key changes.
	// Wired in main; nil in tests that do not exercise provider changes.
	RefreshProviders func(ctx context.Context)
	Trigger          func()
	Now              func() time.Time

	// Assistant is the chat runtime; nil when no tool-capable model is set.
	Assistant *assistant.Agent
	// Auth verifies credentials and tokens. It is mandatory for the API.
	Auth *auth.Manager

	// BrowserName and ModelName are reported in /ui/state. They come from the
	// actual clients, so the UI never has to guess from key presence.
	BrowserName string
	ModelName   string

	// Model is the live model slot. Setting a model swaps it in place, so the
	// writer, the assistant and the agent pick it up without a restart.
	Model *llm.Switch
}

// New builds the HTTP surface: the embedded React dashboard and tracker on /,
// and the JSON API under /api/v1.
func New(log *slog.Logger, st *store.Store, svc *service.Service, ag *agent.Agent, mailSvc *mail.Service, model llm.Client, enrichClient *enrich.Switch, authMgr *auth.Manager, trigger func()) (*echo.Echo, *Server) {
	if log == nil {
		log = slog.Default()
	}
	if svc == nil {
		svc = service.New(st, model, log)
	}
	svc.Trigger = trigger
	s := &Server{
		Log: log, Store: st, Logs: st.Logs, Agent: ag, Svc: svc, LLM: model, Mail: mailSvc, Enrich: enrichClient,
		Auth: authMgr, HTTP: agent.SafeClient(), Trigger: trigger,
		Now: func() time.Time { return time.Now().UTC() },
	}
	e := echo.New()
	e.Use(
		middleware.Recover(),
		middleware.RequestID(),
		s.requestLogger(),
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
	serveIndex := func(c *echo.Context) error {
		if indexErr != nil {
			return c.String(http.StatusInternalServerError, "dashboard build missing: run make ui")
		}
		c.Response().Header().Set("Cache-Control", "no-cache")
		return c.Blob(http.StatusOK, "text/html; charset=utf-8", indexHTML)
	}
	e.GET("/", serveIndex)
	e.GET("/login", serveIndex)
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
	serveRootAsset := func(c *echo.Context, name string) error {
		body, err := web.Dist.ReadFile("dist/" + name)
		if err != nil {
			return c.NoContent(http.StatusNotFound)
		}
		contentType := mime.TypeByExtension(path.Ext(name))
		if contentType == "" {
			contentType = "application/octet-stream"
		}
		c.Response().Header().Set("Cache-Control", "public, max-age=3600")
		return c.Blob(http.StatusOK, contentType, body)
	}
	e.GET("/favicon.svg", func(c *echo.Context) error { return serveRootAsset(c, "favicon.svg") })
	e.GET("/logo.svg", func(c *echo.Context) error { return serveRootAsset(c, "logo.svg") })
	g := e.Group("/api/v1")
	g.POST("/auth/login", s.handleLogin)
	g.POST("/auth/refresh", s.handleRefresh)
	g.POST("/auth/logout", s.handleLogout)

	// Everything below requires a valid access token. There is deliberately no
	// route that runs the worker directly; /discover only enqueues a job.
	g = g.Group("", s.requireAuth)
	g.GET("/auth/me", s.handleMe)
	g.GET("/ui/state", s.handleState)
	g.GET("/admin/logs", s.handleLogs)
	g.GET("/admin/logs/export", s.handleLogsExport)
	g.POST("/setup/analyse", s.handleAnalyse)
	g.POST("/setup/apply", s.handleApply)
	g.POST("/setup/complete", s.handleComplete)
	g.PUT("/product", s.handleProduct)
	g.PUT("/agent-prompt", s.handleSetAgentPrompt)
	g.PUT("/offers", s.handleSetOffers)
	g.PUT("/sending", s.handleSetSending)
	g.POST("/discover", s.handleDiscover)
	g.POST("/companies/import", s.handleImport)
	g.POST("/companies/:id/enrich", s.handleEnrichCompany)
	g.DELETE("/companies/:id", s.handleDeleteCompany)
	g.GET("/projects", s.handleListProjects)
	g.POST("/projects", s.handleNewProject)
	g.POST("/projects/:id/activate", s.handleActivateProject)
	g.PATCH("/projects/:id", s.handleUpdateProject)
	g.DELETE("/projects/:id", s.handleDeleteProject)
	g.POST("/mailboxes", s.handleAddMailbox)
	g.POST("/mailboxes/:id/test", s.handleTestMailbox)
	g.GET("/templates", s.handleListTemplates)
	g.POST("/templates", s.handleCreateTemplate)
	g.PATCH("/templates/:id", s.handleUpdateTemplate)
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
	g.DELETE("/integrations/:name", s.handleDeleteIntegration)
	g.GET("/models", s.handleModels)
	g.PUT("/model", s.handleSetModel)
	g.PUT("/pause", s.handlePause)
	g.POST("/chat", s.handleChat)
	g.GET("/chat/thread", s.handleChatThread)
	g.DELETE("/chat/thread", s.handleChatClear)
	g.POST("/chat/undo/:id", s.handleChatUndo)
	g.POST("/backup", s.handleBackup)
	g.GET("/backup/export", s.handleBackupExport)
	g.POST("/backup/import", s.handleBackupImport)
	g.GET("/export", s.handleExport)
	return e, s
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
	DryRun bool   `json:"dry_run"`
}

func (s *Server) handleAnalyse(c *echo.Context) error {
	var req analyseRequest
	if err := c.Bind(&req); err != nil {
		return bad(c, http.StatusBadRequest, "invalid json")
	}
	draft, err := s.Svc.AnalyseSite(c.Request().Context(), req.Domain, req.DryRun)
	if err != nil {
		return bad(c, http.StatusBadRequest, err.Error())
	}
	if req.DryRun {
		return c.JSON(http.StatusOK, draft)
	}
	return c.JSON(http.StatusOK, map[string]any{"ok": true})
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
	err := s.Svc.ApplyICP(c.Request().Context(), service.ApplyInput{
		Domain: req.Domain, ICP: req.ICP, Offers: req.Offers, ProductText: req.ProductText,
	})
	if err != nil {
		return bad(c, http.StatusBadRequest, err.Error())
	}
	return c.JSON(http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleProduct(c *echo.Context) error {
	var req struct {
		Text string `json:"text"`
	}
	if err := c.Bind(&req); err != nil {
		return bad(c, http.StatusBadRequest, "invalid json")
	}
	if err := s.Svc.SetProduct(c.Request().Context(), req.Text); err != nil {
		return bad(c, http.StatusInternalServerError, err.Error())
	}
	return c.JSON(http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleSetAgentPrompt(c *echo.Context) error {
	var req struct {
		Text string `json:"text"`
	}
	if err := c.Bind(&req); err != nil {
		return bad(c, http.StatusBadRequest, "invalid json")
	}
	ctx := c.Request().Context()
	if err := s.Store.SetSetting(ctx, assistant.AgentPromptKey, strings.TrimSpace(req.Text)); err != nil {
		return bad(c, http.StatusInternalServerError, err.Error())
	}
	s.Store.AddEvent(ctx, "settings", "agent prompt updated", false)
	return c.JSON(http.StatusOK, map[string]any{"ok": true})
}

type offersRequest struct {
	Offers []store.Offer `json:"offers"`
}

func (s *Server) handleSetOffers(c *echo.Context) error {
	var req offersRequest
	if err := c.Bind(&req); err != nil {
		return bad(c, http.StatusBadRequest, "invalid json")
	}
	if err := s.Svc.SetOffers(c.Request().Context(), req.Offers); err != nil {
		return bad(c, http.StatusBadRequest, err.Error())
	}
	s.Store.AddEvent(c.Request().Context(), "settings", "offers updated", false)
	return c.JSON(http.StatusOK, map[string]any{"ok": true})
}

// sendingPatch carries only the guardrails the dashboard edits. A nil field is
// left alone, so the pause switch and other server-owned fields survive.
type sendingPatch struct {
	MaxCredits    *int     `json:"max_credits"`
	DailySends    *int     `json:"daily_sends"`
	PerCompanyDay *int     `json:"per_company_per_day"`
	BounceKill    *float64 `json:"bounce_kill"`
	QuietStart    *string  `json:"quiet_start"`
	QuietEnd      *string  `json:"quiet_end"`
	Timezone      *string  `json:"timezone"`
	PostalAddress *string  `json:"postal_address"`
	OptOut        *string  `json:"optout"`
	CatchAll      *bool    `json:"catch_all"`
	StopOnReply   *bool    `json:"stop_on_reply"`
	SendWindow    *string  `json:"send_window"`
}

func (s *Server) handleSetSending(c *echo.Context) error {
	var req sendingPatch
	if err := c.Bind(&req); err != nil {
		return bad(c, http.StatusBadRequest, "invalid json")
	}
	ctx := c.Request().Context()
	_, _, _, sending, _, _ := s.Store.Settings(ctx)
	if req.MaxCredits != nil {
		sending.MaxCredits = *req.MaxCredits
	}
	if req.DailySends != nil {
		sending.DailySends = *req.DailySends
	}
	if req.PerCompanyDay != nil {
		sending.PerCompanyDay = *req.PerCompanyDay
	}
	if req.BounceKill != nil {
		sending.BounceKill = *req.BounceKill
	}
	if req.QuietStart != nil {
		sending.QuietStart = strings.TrimSpace(*req.QuietStart)
	}
	if req.QuietEnd != nil {
		sending.QuietEnd = strings.TrimSpace(*req.QuietEnd)
	}
	if req.Timezone != nil {
		sending.Timezone = strings.TrimSpace(*req.Timezone)
	}
	if req.PostalAddress != nil {
		sending.PostalAddress = strings.TrimSpace(*req.PostalAddress)
	}
	if req.OptOut != nil {
		sending.OptOut = strings.TrimSpace(*req.OptOut)
	}
	if req.CatchAll != nil {
		sending.CatchAll = *req.CatchAll
	}
	if req.StopOnReply != nil {
		sending.StopOnReply = *req.StopOnReply
	}
	if req.SendWindow != nil {
		sending.SendWindow = strings.TrimSpace(*req.SendWindow)
	}
	if err := s.Svc.SetSending(ctx, sending); err != nil {
		return bad(c, http.StatusBadRequest, err.Error())
	}
	// The enrich client carries its per-run credit cap, so rebuild it when the
	// budget changes instead of waiting for a restart.
	if s.RefreshProviders != nil {
		s.RefreshProviders(ctx)
	}
	s.Store.AddEvent(ctx, "settings", "sending rules updated", false)
	return c.JSON(http.StatusOK, map[string]any{"ok": true, "sending": sending})
}

func (s *Server) handleComplete(c *echo.Context) error {
	if err := s.Svc.CompleteSetup(c.Request().Context()); err != nil {
		return bad(c, http.StatusInternalServerError, err.Error())
	}
	return c.JSON(http.StatusOK, map[string]any{"ok": true})
}

// ------------------------------------------------------------ discovery

func (s *Server) handleDiscover(c *echo.Context) error {
	ctx := c.Request().Context()
	job, err := s.Svc.Discover(ctx)
	if errors.Is(err, store.ErrJobExists) {
		return bad(c, http.StatusConflict, "discovery already queued")
	}
	if err != nil {
		return bad(c, http.StatusInternalServerError, err.Error())
	}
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
	imported, skipped := s.Svc.ImportDomains(c.Request().Context(), req.Text)
	return c.JSON(http.StatusOK, map[string]any{"imported": imported, "skipped": skipped})
}

// handleEnrichCompany runs Enrich for one company on demand (the "Find another"
// button). It returns how many new contacts were stored and verified.
func (s *Server) handleEnrichCompany(c *echo.Context) error {
	if s.Agent == nil {
		return bad(c, http.StatusServiceUnavailable, "agent unavailable")
	}
	found, verified, err := s.Agent.EnrichCompany(c.Request().Context(), c.Param("id"))
	if err != nil {
		var insufficient *enrich.InsufficientCreditsError
		switch {
		case errors.As(err, &insufficient) || errors.Is(err, enrich.CreditCapError):
			return bad(c, http.StatusPaymentRequired, err.Error())
		case errors.Is(err, agent.ErrCompanyNotFound):
			return bad(c, http.StatusNotFound, err.Error())
		case errors.Is(err, enrich.ErrNotConfigured):
			return bad(c, http.StatusServiceUnavailable, err.Error())
		}
		return bad(c, http.StatusBadGateway, err.Error())
	}
	return c.JSON(http.StatusOK, map[string]any{"ok": true, "found": found, "verified": verified})
}

func (s *Server) handleDeleteCompany(c *echo.Context) error {
	ctx := c.Request().Context()
	company, err := s.Store.CompanyByID(ctx, c.Param("id"))
	if errors.Is(err, sql.ErrNoRows) {
		return bad(c, http.StatusNotFound, "company not found")
	}
	if err != nil {
		return bad(c, http.StatusInternalServerError, err.Error())
	}
	if err := s.Store.DeleteCompany(ctx, company.ID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return bad(c, http.StatusNotFound, "company not found")
		}
		return bad(c, http.StatusInternalServerError, err.Error())
	}
	s.Store.AddEvent(ctx, "leads", "company removed · "+company.Domain, false)
	return c.JSON(http.StatusOK, map[string]any{"ok": true, "id": company.ID})
}

type projectRequest struct {
	Name   string `json:"name"`
	Domain string `json:"domain"`
}

func (s *Server) handleListProjects(c *echo.Context) error {
	projects, err := s.Store.ListProjects(c.Request().Context())
	if err != nil {
		return bad(c, http.StatusInternalServerError, err.Error())
	}
	return c.JSON(http.StatusOK, map[string]any{"projects": projects})
}

func (s *Server) handleActivateProject(c *echo.Context) error {
	p, err := s.Svc.SwitchProject(c.Request().Context(), c.Param("id"))
	if err != nil {
		return bad(c, http.StatusNotFound, "project not found")
	}
	return c.JSON(http.StatusOK, map[string]any{"ok": true, "project": p})
}

func (s *Server) handleUpdateProject(c *echo.Context) error {
	var req struct {
		Name        string `json:"name"`
		Description string `json:"description"`
	}
	if err := c.Bind(&req); err != nil {
		return bad(c, http.StatusBadRequest, "invalid json")
	}
	if strings.TrimSpace(req.Name) == "" {
		return bad(c, http.StatusBadRequest, "project name is required")
	}
	p, err := s.Store.UpdateProject(c.Request().Context(), c.Param("id"), req.Name, req.Description)
	if errors.Is(err, sql.ErrNoRows) {
		return bad(c, http.StatusNotFound, "project not found")
	}
	if err != nil {
		return bad(c, http.StatusInternalServerError, err.Error())
	}
	return c.JSON(http.StatusOK, map[string]any{"ok": true, "project": p})
}

func (s *Server) handleDeleteProject(c *echo.Context) error {
	if err := s.Store.DeleteProject(c.Request().Context(), c.Param("id")); err != nil {
		return bad(c, http.StatusBadRequest, err.Error())
	}
	return c.JSON(http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleNewProject(c *echo.Context) error {
	var req projectRequest
	if err := c.Bind(&req); err != nil {
		return bad(c, http.StatusBadRequest, "invalid json")
	}
	ctx := c.Request().Context()
	if _, err := s.Svc.NewProject(ctx, req.Name, req.Domain); err != nil {
		return bad(c, http.StatusBadRequest, err.Error())
	}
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
		DMARC: mail.CheckDMARC(ctx, domain.DomainOf(email)),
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
		_ = s.Store.UpdateMailboxCheck(ctx, mb.ID, "bad", mb.DMARC, err.Error())
		s.Store.AddEvent(ctx, "mailbox", mb.Email+" · test failed: "+err.Error(), false)
		return bad(c, http.StatusBadGateway, err.Error())
	}
	dmarc := mail.CheckDMARC(ctx, domain.DomainOf(mb.Email))
	_ = s.Store.UpdateMailboxCheck(ctx, mb.ID, "ok", dmarc, "")
	text := mb.Email + " · SMTP and IMAP login ok"
	if dmarc {
		text += " · DMARC ok"
	} else {
		text += " · DMARC missing"
	}
	s.Store.AddEvent(ctx, "mailbox", text, false)
	return c.JSON(http.StatusOK, map[string]any{"ok": true, "test": "smtp ok · imap ok", "dmarc": dmarc})
}

// --------------------------------------------------------------- templates

type templateRequest struct {
	Name  string               `json:"name"`
	Offer string               `json:"offer"`
	On    *bool                `json:"on"`
	Steps []store.TemplateStep `json:"steps"`
}

func (s *Server) handleListTemplates(c *echo.Context) error {
	tpls, err := s.Store.ListTemplates(c.Request().Context())
	if err != nil {
		return bad(c, http.StatusInternalServerError, err.Error())
	}
	return c.JSON(http.StatusOK, map[string]any{"templates": tpls})
}

func (s *Server) handleCreateTemplate(c *echo.Context) error {
	var req templateRequest
	if err := c.Bind(&req); err != nil {
		return bad(c, http.StatusBadRequest, "invalid json")
	}
	id, err := s.Svc.CreateTemplate(c.Request().Context(), req.Name, req.Offer, req.Steps)
	if err != nil {
		return bad(c, http.StatusBadRequest, err.Error())
	}
	return c.JSON(http.StatusCreated, map[string]any{"ok": true, "id": id})
}

func (s *Server) handleUpdateTemplate(c *echo.Context) error {
	var req templateRequest
	if err := c.Bind(&req); err != nil {
		return bad(c, http.StatusBadRequest, "invalid json")
	}
	if err := s.Svc.UpdateTemplate(c.Request().Context(), c.Param("id"), &req.Name, &req.Offer, req.On, req.Steps); err != nil {
		return bad(c, http.StatusBadRequest, err.Error())
	}
	return c.JSON(http.StatusOK, map[string]any{"ok": true})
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
	result, err := s.Svc.Enroll(c.Request().Context(), req.TemplateID, req.CompanyIDs)
	if err != nil {
		return bad(c, http.StatusBadRequest, err.Error())
	}
	return c.JSON(http.StatusOK, map[string]any{"ok": true, "campaign_id": result.CampaignID, "drafts": result.Drafts})
}

type statusRequest struct {
	Status string `json:"status"`
}

func (s *Server) handleCampaignStatus(c *echo.Context) error {
	var req statusRequest
	if err := c.Bind(&req); err != nil {
		return bad(c, http.StatusBadRequest, "invalid json")
	}
	if err := s.Svc.SetCampaignStatus(c.Request().Context(), c.Param("id"), req.Status); err != nil {
		return bad(c, http.StatusBadRequest, err.Error())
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
	if err := s.Svc.RejectDraft(c.Request().Context(), c.Param("id")); err != nil {
		return bad(c, http.StatusConflict, err.Error())
	}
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
	n, err := s.Svc.BulkReject(c.Request().Context(), req.IDs)
	if err != nil {
		return bad(c, http.StatusInternalServerError, err.Error())
	}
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
	err := s.Svc.EditDraft(c.Request().Context(), c.Param("id"), req.Subject, req.Body)
	if err != nil {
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
	if err := s.Svc.Snooze(c.Request().Context(), c.Param("id"), req.Days); err != nil {
		return bad(c, http.StatusInternalServerError, err.Error())
	}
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
	if err := s.Svc.Suppress(c.Request().Context(), req.Value, req.Kind, req.Reason, req.ConversationID); err != nil {
		return bad(c, http.StatusBadRequest, err.Error())
	}
	return c.JSON(http.StatusOK, map[string]any{"ok": true})
}

// ---------------------------------------------------------------- signals

func (s *Server) handleSignal(c *echo.Context) error {
	var req statusRequest
	if err := c.Bind(&req); err != nil {
		return bad(c, http.StatusBadRequest, "invalid json")
	}
	if err := s.Svc.SetSignal(c.Request().Context(), c.Param("code"), req.Status); err != nil {
		return bad(c, http.StatusBadRequest, err.Error())
	}
	return c.JSON(http.StatusOK, map[string]any{"ok": true})
}

// ----------------------------------------------------------- integrations

type integrationRequest struct {
	Value string `json:"value"`
	// Pair carries the second half of a two-part credential, e.g. DataForSEO's
	// password next to its login.
	Pair string `json:"pair"`
}

// refreshProvidersFor rebuilds the provider clients after one of their keys
// changes, so the agent and assistant pick the change up without a restart.
// LLM keys rebuild the live model slot from the remaining keys, so deleting the
// last one disables the writer and chat immediately (an env key still wins).
func (s *Server) refreshProvidersFor(ctx context.Context, name string) {
	switch name {
	case "SERPER_API_KEY", "ENRICH_API_KEY", "DATAFORSEO_LOGIN", "DATAFORSEO_PASSWORD",
		"ANTHROPIC_API_KEY", "OPENAI_API_KEY", "COMMANDCODE_API_KEY":
		if s.RefreshProviders != nil {
			s.RefreshProviders(ctx)
		}
	}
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
	if name == "DATAFORSEO_LOGIN" {
		login, password := dataforseo.NormalizeCredentials(req.Value, req.Pair)
		if login == "" || password == "" {
			return bad(c, http.StatusBadRequest, "DataForSEO needs login and password, or base64 of login:password")
		}
		req.Value, req.Pair = login, password
	}
	if pair := TwoFieldSecrets[name]; pair != "" {
		if strings.TrimSpace(req.Value) == "" || strings.TrimSpace(req.Pair) == "" {
			return bad(c, http.StatusBadRequest, pair+" is required with "+name)
		}
		if err := s.Store.PutSecret(ctx, pair, req.Pair); err != nil {
			return bad(c, http.StatusInternalServerError, err.Error())
		}
	}
	if err := s.Store.PutSecret(ctx, name, req.Value); err != nil {
		return bad(c, http.StatusInternalServerError, err.Error())
	}
	s.Store.AddEvent(ctx, "integration", name+" stored encrypted", false)
	s.refreshProvidersFor(ctx, name)
	return c.JSON(http.StatusOK, map[string]any{"ok": true})
}

// handleDeleteIntegration removes a stored key. An environment value cannot be
// deleted from the UI, so the response says whether the key is still live.
func (s *Server) handleDeleteIntegration(c *echo.Context) error {
	ctx := c.Request().Context()
	name := strings.ToUpper(c.Param("name"))
	known := false
	for _, i := range integrationCatalog {
		if i.Name == name {
			known = true
			break
		}
	}
	if !known {
		return bad(c, http.StatusNotFound, "unknown integration "+name)
	}
	if err := s.Store.DeleteSecret(ctx, name); err != nil {
		return bad(c, http.StatusInternalServerError, err.Error())
	}
	if pair := TwoFieldSecrets[name]; pair != "" {
		_ = s.Store.DeleteSecret(ctx, pair)
	}
	tests := map[string]string{}
	_ = s.Store.GetSetting(ctx, "integration_tests", &tests)
	delete(tests, name)
	_ = s.Store.SetSetting(ctx, "integration_tests", tests)
	s.Store.AddEvent(ctx, "integration", name+" removed", false)
	s.refreshProvidersFor(ctx, name)
	fromEnv := s.env(name) != ""
	msg := "removed"
	if fromEnv {
		msg = "removed from the store; still set in the environment"
	}
	return c.JSON(http.StatusOK, map[string]any{"ok": true, "env": fromEnv, "message": msg})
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
	case "DATAFORSEO_LOGIN":
		password := s.Store.EnvOrSecret(ctx, "DATAFORSEO_PASSWORD")
		login, password := dataforseo.NormalizeCredentials(key, password)
		if login == "" || password == "" {
			return "", fmt.Errorf("DATAFORSEO_LOGIN/PASSWORD are not both set")
		}
		// user_data is free and only needs working credentials.
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.dataforseo.com/v3/appendix/user_data", nil)
		req.SetBasicAuth(login, password)
		res, err := s.HTTP.Do(req)
		if err != nil {
			return "", err
		}
		defer res.Body.Close()
		payload, _ := io.ReadAll(io.LimitReader(res.Body, 64<<10))
		if res.StatusCode >= 300 {
			detail := strings.TrimSpace(string(payload))
			if len(detail) > 140 {
				detail = detail[:140]
			}
			return "", fmt.Errorf("dataforseo: %d %s", res.StatusCode, detail)
		}
		return "ok", nil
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
		// The /models catalogue is public on CommandCode, so it cannot validate
		// a key. Send one cheap completion instead, which returns 401 on a bad
		// key and proves the model and the endpoint actually work.
		provider := llm.ProviderFor(name)
		model := firstNonEmpty(s.defaultModel(ctx, provider), llm.DefaultModel(provider))
		client := llm.New(provider, key, model, llm.BaseURL(provider), s.HTTP)
		if client == nil {
			return "", fmt.Errorf("%s: unsupported provider", name)
		}
		if _, err := client.Complete(ctx, "Reply with ok.", "ok"); err != nil {
			return "", err
		}
		return "ok · " + model, nil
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
	if err := s.Svc.Pause(c.Request().Context(), req.Paused, req.Reason); err != nil {
		return bad(c, http.StatusInternalServerError, err.Error())
	}
	return c.JSON(http.StatusOK, map[string]any{"ok": true, "paused": req.Paused})
}

func (s *Server) handleBackup(c *echo.Context) error {
	path, err := s.Svc.Backup(c.Request().Context())
	if err != nil {
		return bad(c, http.StatusInternalServerError, err.Error())
	}
	return c.JSON(http.StatusOK, map[string]any{"ok": true, "path": path})
}

func (s *Server) handleBackupExport(c *echo.Context) error {
	ctx := c.Request().Context()
	tmp, err := os.CreateTemp("", "barney-backup-*.tar.gz")
	if err != nil {
		return bad(c, http.StatusInternalServerError, err.Error())
	}
	path := tmp.Name()
	defer os.Remove(path)
	if err := s.Store.ExportBackup(ctx, tmp); err != nil {
		_ = tmp.Close()
		return bad(c, http.StatusInternalServerError, err.Error())
	}
	if err := tmp.Close(); err != nil {
		return bad(c, http.StatusInternalServerError, err.Error())
	}
	f, err := os.Open(path)
	if err != nil {
		return bad(c, http.StatusInternalServerError, err.Error())
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return bad(c, http.StatusInternalServerError, err.Error())
	}
	filename := "barney-backup-" + s.now().Format("20060102-150405") + ".tar.gz"
	c.Response().Header().Set("Content-Type", "application/gzip")
	c.Response().Header().Set("Content-Disposition", `attachment; filename="`+filename+`"`)
	c.Response().Header().Set("Content-Length", fmt.Sprintf("%d", info.Size()))
	c.Response().Header().Set("Cache-Control", "no-store")
	c.Response().WriteHeader(http.StatusOK)
	_, err = io.Copy(c.Response(), f)
	return err
}

func (s *Server) handleBackupImport(c *echo.Context) error {
	ctx := c.Request().Context()
	r := c.Request()
	r.Body = http.MaxBytesReader(c.Response(), r.Body, store.MaxBackupUploadBytes)
	fh, err := c.FormFile("backup")
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			return bad(c, http.StatusRequestEntityTooLarge, "backup file too large")
		}
		return bad(c, http.StatusBadRequest, `upload a backup archive in the "backup" field`)
	}
	if fh.Size > store.MaxBackupUploadBytes {
		return bad(c, http.StatusRequestEntityTooLarge, "backup file too large")
	}
	f, err := fh.Open()
	if err != nil {
		return bad(c, http.StatusBadRequest, err.Error())
	}
	defer f.Close()
	result, err := s.Store.RestoreBackup(ctx, f)
	if err != nil {
		if errors.Is(err, store.ErrInvalidBackup) {
			return bad(c, http.StatusBadRequest, err.Error())
		}
		return bad(c, http.StatusInternalServerError, err.Error())
	}
	s.Store.AddEvent(ctx, "backup", fmt.Sprintf("backup imported · %d projects restored", result.Projects), false)
	return c.JSON(http.StatusOK, map[string]any{
		"ok":                true,
		"projects":          result.Projects,
		"pre_import_backup": result.PreImportBackup,
	})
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
