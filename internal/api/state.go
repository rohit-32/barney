package api

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/oc-products/barney/internal/assistant"
	"github.com/oc-products/barney/internal/dataforseo"
	"github.com/oc-products/barney/internal/mail"
	"github.com/oc-products/barney/internal/store"
)

// uiState is the single document the dashboard reads, shaped exactly like the
// mock's `S` object.
type uiState struct {
	View      string `json:"view"`
	Onboarded bool   `json:"onboarded"`
	// SiteSet and ICPSet let the checklist report progress before the wizard is
	// marked complete; Onboarded alone would show 0 of 4 with a site and ICP saved.
	SiteSet   bool        `json:"siteSet"`
	ICPSet    bool        `json:"icpSet"`
	SetupStep int         `json:"setupStep"`
	Paused    bool        `json:"paused"`
	Project   uiProject   `json:"project"`
	Mailboxes []uiMailbox `json:"mailboxes"`
	ICP       store.ICP   `json:"icp"`
	// Product is the one-line "what we sell" brief the writer uses. Empty means
	// every template repeats the signal instead of describing the work.
	Product            string                  `json:"product"`
	AgentPrompt        string                  `json:"agentPrompt"`
	AgentPromptDefault string                  `json:"agentPromptDefault"`
	Offers             []store.Offer           `json:"offers"`
	Companies          []uiCompany             `json:"companies"`
	Excluded           []uiExcluded            `json:"excluded"`
	Templates          []uiTemplate            `json:"templates"`
	Outbox             []uiOutbox              `json:"outbox"`
	Convos             []uiConvo               `json:"convos"`
	Suppressed         []uiSuppressed          `json:"suppressed"`
	Signals            []uiSignal              `json:"signals"`
	Integrations       []uiIntegration         `json:"integrations"`
	Events             [][4]string             `json:"events"`
	SentToday          int                     `json:"sentToday"`
	SentCap            int                     `json:"sentCap"`
	Replies            int                     `json:"replies"`
	NeedsYou           int                     `json:"needsYou"`
	Sending            store.Sending           `json:"sending"`
	Capabilities       uiCapabilities          `json:"capabilities"`
	Discovery          store.DiscoveryProgress `json:"discovery"`
	Projects           []uiProjectRef          `json:"projects"`
}

type uiProjectRef struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Domain      string `json:"domain"`
	Description string `json:"description"`
	Active      bool   `json:"active"`
}

type uiCapabilities struct {
	Browser     string `json:"browser"`
	Serper      bool   `json:"serper"`
	Enrich      bool   `json:"enrich"`
	DataForSEO  bool   `json:"dataforseo"`
	LLM         string `json:"llm"`
	ChatEnabled bool   `json:"chat"`
	// ModelProvider and Model are the operator's saved choice, empty when the
	// install is still on the boot-time default.
	ModelProvider string `json:"model_provider"`
	Model         string `json:"model"`
}

type uiProject struct {
	Name        string `json:"name"`
	Domain      string `json:"domain"`
	Description string `json:"description"`
}

type uiMailbox struct {
	ID         string `json:"id"`
	Email      string `json:"email"`
	Provider   string `json:"provider"`
	WarmupDay  int    `json:"warmupDay"`
	Allowance  int    `json:"allowance"`
	Cap        int    `json:"cap"`
	Status     string `json:"status"`
	DMARC      bool   `json:"dmarc"`
	Error      string `json:"error,omitempty"`
	Display    string `json:"display,omitempty"`
	Credential string `json:"-"`
}

type uiCompany struct {
	ID        string       `json:"id"`
	Name      string       `json:"name"`
	Domain    string       `json:"domain"`
	Size      int          `json:"size"`
	Geo       string       `json:"geo"`
	Score     int          `json:"score"`
	Signals   [][2]string  `json:"signals"`
	Prospects []uiProspect `json:"prospects"`
}

type uiProspect struct {
	Name   string `json:"name"`
	Title  string `json:"title"`
	Email  string `json:"email"`
	Status string `json:"status"`
	Score  int    `json:"score"`
}

type uiExcluded struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Domain string `json:"domain"`
	Reason string `json:"reason"`
}

type uiTemplate struct {
	ID        string               `json:"id"`
	Name      string               `json:"name"`
	Offer     string               `json:"offer"`
	On        bool                 `json:"on"`
	Enrolled  int                  `json:"enrolled"`
	ReplyRate string               `json:"replyRate"`
	Steps     []store.TemplateStep `json:"steps"`
}

type uiOutbox struct {
	ID      string `json:"id"`
	To      string `json:"to"`
	Company string `json:"company"`
	Email   string `json:"email"`
	Step    int    `json:"step"`
	Tpl     string `json:"tpl"`
	Hook    string `json:"hook"`
	Score   int    `json:"score"`
	Status  string `json:"status"`
	SendAt  string `json:"sendAt"`
	Subject string `json:"subject"`
	Body    string `json:"body"`
	Kind    string `json:"kind"`
}

type uiConvo struct {
	ID      string     `json:"id"`
	From    string     `json:"from"`
	Company string     `json:"company"`
	Email   string     `json:"email"`
	Intent  string     `json:"intent"`
	Status  string     `json:"status"`
	When    string     `json:"when"`
	Unread  bool       `json:"unread"`
	Thread  []uiThread `json:"thread"`
	Draft   string     `json:"draft"`
	Snooze  string     `json:"snooze"`
	DraftID string     `json:"draft_id"`
}

type uiThread struct {
	Who  string `json:"who"`
	Me   bool   `json:"me"`
	Body string `json:"body"`
}

type uiSuppressed struct {
	Value  string `json:"value"`
	Reason string `json:"reason"`
	Source string `json:"source"`
	At     string `json:"at"`
}

type uiSignal struct {
	Code   string `json:"code"`
	Label  string `json:"label"`
	Cat    string `json:"cat"`
	Status string `json:"status"`
	Cost   string `json:"cost"`
	Hits   int    `json:"hits"`
}

// TwoFieldSecrets need a companion value typed alongside the key.
var TwoFieldSecrets = map[string]string{"DATAFORSEO_LOGIN": "DATAFORSEO_PASSWORD"}

type uiIntegration struct {
	Name  string `json:"name"`
	Label string `json:"label"`
	Set   bool   `json:"set"`
	Test  string `json:"test"`
	Used  string `json:"used"`
	// Deletable is true only when the key lives in the encrypted store. A key
	// that comes from the environment cannot be removed from the dashboard.
	Deletable bool `json:"deletable"`
	// PairField names a second secret the provider also needs, so the form can
	// ask for both (DataForSEO login + password).
	PairField string `json:"pair_field,omitempty"`
}

func (s *Server) buildState(ctx context.Context) (uiState, error) {
	now := s.now()
	project, err := s.Store.ActiveProject(ctx)
	if err != nil {
		return uiState{}, err
	}
	icp, offers, setup, sending, product, _ := s.Store.Settings(ctx)
	if icp.Industries == nil {
		icp.Industries = []string{}
	}
	if icp.Titles == nil {
		icp.Titles = []string{}
	}
	if icp.Geo == nil {
		icp.Geo = []string{}
	}
	if icp.Triggers == nil {
		icp.Triggers = []string{}
	}
	if icp.Exclude == nil {
		icp.Exclude = []string{}
	}
	if offers == nil {
		offers = []store.Offer{}
	}
	agentPrompt := assistant.DefaultSystemPrompt
	var customPrompt string
	if err := s.Store.GetSetting(ctx, assistant.AgentPromptKey, &customPrompt); err == nil && strings.TrimSpace(customPrompt) != "" {
		agentPrompt = customPrompt
	}
	st := uiState{
		View:      "today",
		Onboarded: setup.Completed,
		SetupStep: setup.Step,
		// The checklist below asks "is each step done", not "did the wizard
		// finish": a site that was analysed and an ICP that holds industries are
		// facts even while the wizard sits at step 2.
		SiteSet:            project.Domain != "",
		ICPSet:             len(icp.Industries) > 0 && len(icp.Titles) > 0,
		Paused:             sending.Paused,
		Project:            uiProject{Name: project.Name, Domain: project.Domain, Description: project.Description},
		ICP:                icp,
		Product:            product,
		AgentPrompt:        agentPrompt,
		AgentPromptDefault: assistant.DefaultSystemPrompt,
		Offers:             offers,
		Sending:            sending,
	}
	sentToday, sentCap := s.Store.DailySendCounts(ctx)
	st.SentToday, st.SentCap = sentToday, sentCap
	_, replies, _ := s.Store.SentStats(ctx)
	st.Replies = replies
	st.NeedsYou = s.Store.NeedsYouCount(ctx)

	mailboxes, _ := s.Store.ListMailboxes(ctx)
	for _, mb := range mailboxes {
		day := mail.WarmupDay(store.ParseStamp(mb.WarmupStarted), now)
		st.Mailboxes = append(st.Mailboxes, uiMailbox{
			ID: mb.ID, Email: mb.Email, Provider: providerLabel(mb.Provider),
			WarmupDay: day, Allowance: mail.Allowance(day, mb.DailyCap), Cap: mb.DailyCap,
			Status: mb.Status, DMARC: mb.DMARC, Error: mb.LastError,
		})
	}
	if st.Mailboxes == nil {
		st.Mailboxes = []uiMailbox{}
	}

	companies, _ := s.Store.ListCompanies(ctx)
	for _, c := range companies {
		uc := uiCompany{ID: c.ID, Name: c.Name, Domain: c.Domain, Size: c.Size, Geo: c.Geo, Score: c.Score, Signals: [][2]string{}, Prospects: []uiProspect{}}
		obs, _ := s.Store.Observations(ctx, c.ID)
		for _, o := range obs {
			value := o.Value
			if value == "" {
				value = o.Code
			}
			uc.Signals = append(uc.Signals, [2]string{o.Code, value})
		}
		prospects, _ := s.Store.ProspectsByCompany(ctx, c.ID)
		for _, p := range prospects {
			uc.Prospects = append(uc.Prospects, uiProspect{Name: p.Name, Title: p.Title, Email: p.Email, Status: p.EmailStatus, Score: p.Score})
		}
		st.Companies = append(st.Companies, uc)
	}
	if st.Companies == nil {
		st.Companies = []uiCompany{}
	}

	excluded, _ := s.Store.ExcludedCompanies(ctx)
	for _, c := range excluded {
		st.Excluded = append(st.Excluded, uiExcluded{ID: c.ID, Name: c.Name, Domain: c.Domain, Reason: firstNonEmpty(c.Reason, "filtered")})
	}
	if st.Excluded == nil {
		st.Excluded = []uiExcluded{}
	}

	tpls, enrolled, rates, _ := s.Store.TemplatesWithStats(ctx)
	for _, t := range tpls {
		steps := t.Steps
		if steps == nil {
			steps = []store.TemplateStep{}
		}
		st.Templates = append(st.Templates, uiTemplate{
			ID: t.ID, Name: t.Name, Offer: t.Offer, On: t.On,
			Enrolled: enrolled[t.ID], ReplyRate: firstNonEmpty(rates[t.ID], "—"), Steps: steps,
		})
	}
	if st.Templates == nil {
		st.Templates = []uiTemplate{}
	}

	rows, _ := s.Store.OutboxForUI(ctx)
	for _, o := range rows {
		hook := o.SignalCode
		if hook == "" {
			hook = "no signal"
		}
		status := o.Status
		if status == "hold" {
			status = "hold"
		}
		st.Outbox = append(st.Outbox, uiOutbox{
			ID: o.ID, To: o.ProspectName, Company: o.Company, Email: o.Email,
			Step: o.Step, Tpl: o.TemplateName, Hook: hook, Score: o.Score,
			Status: status, SendAt: sendAtLabel(o.SendAt, o.Status, now),
			Subject: o.Subject, Body: o.Body, Kind: o.Kind,
		})
	}
	if st.Outbox == nil {
		st.Outbox = []uiOutbox{}
	}

	convos, _ := s.Store.Conversations(ctx)
	for _, c := range convos {
		p, _ := s.Store.ProspectByID(ctx, c.ProspectID)
		company, _ := s.Store.CompanyByID(ctx, c.CompanyID)
		uc := uiConvo{
			ID: c.ID, From: p.Name, Company: company.Name, Email: p.Email,
			Intent: firstNonEmpty(c.LastIntent, "reply"), Status: c.Status,
			Snooze: dateLabel(c.SnoozedUntil), Thread: []uiThread{},
		}
		uc.Unread = c.Status == "needs_you"
		uc.Thread = s.thread(ctx, p, c)
		if len(uc.Thread) > 0 {
			uc.When = "recently"
			inbound, _ := s.Store.InboundForProspect(ctx, p.ID, 1)
			if len(inbound) > 0 {
				uc.When = relTime(store.ParseStamp(inbound[0].ReceivedAt), now)
			}
		}
		if d, err := s.Store.LatestReplyDraft(ctx, p.ID); err == nil {
			uc.Draft = d.Body
			uc.DraftID = d.ID
		}
		st.Convos = append(st.Convos, uc)
	}
	if st.Convos == nil {
		st.Convos = []uiConvo{}
	}

	supp, _ := s.Store.ListSuppressions(ctx)
	for _, x := range supp {
		st.Suppressed = append(st.Suppressed, uiSuppressed{Value: x.Value, Reason: x.Reason, Source: x.Source, At: shortDate(store.ParseStamp(x.CreatedAt))})
	}
	if st.Suppressed == nil {
		st.Suppressed = []uiSuppressed{}
	}

	st.Signals = s.signals(ctx)
	st.Integrations = s.integrations(ctx)
	st.Capabilities = s.capabilities(ctx)
	_ = s.Store.GetSetting(ctx, store.DiscoverProgressKey, &st.Discovery)
	projects, _ := s.Store.ListProjects(ctx)
	for _, p := range projects {
		st.Projects = append(st.Projects, uiProjectRef{ID: p.ID, Name: p.Name, Domain: p.Domain, Description: p.Description, Active: p.Active})
	}
	if st.Projects == nil {
		st.Projects = []uiProjectRef{}
	}

	events, _ := s.Store.RecentEvents(ctx, 12)
	for _, e := range events {
		flag := ""
		if e.NeedsYou {
			flag = "needs you"
		}
		st.Events = append(st.Events, [4]string{relTime(store.ParseStamp(e.At), now), e.Kind, e.Text, flag})
	}
	if st.Events == nil {
		st.Events = [][4]string{}
	}
	return st, nil
}

func (s *Server) thread(ctx context.Context, p store.Prospect, c store.Conversation) []uiThread {
	type entry struct {
		at   time.Time
		item uiThread
	}
	var entries []entry
	sent, _ := s.Store.SentForProspect(ctx, p.ID, 50)
	for _, o := range sent {
		entries = append(entries, entry{at: store.ParseStamp(o.SentAt), item: uiThread{Who: "You", Me: true, Body: o.Body}})
	}
	inbound, _ := s.Store.InboundForProspect(ctx, p.ID, 50)
	for _, m := range inbound {
		if m.Kind != "reply" {
			continue
		}
		entries = append(entries, entry{at: store.ParseStamp(m.ReceivedAt), item: uiThread{Who: p.Name, Body: m.Body}})
	}
	sort.SliceStable(entries, func(i, j int) bool { return entries[i].at.Before(entries[j].at) })
	out := make([]uiThread, 0, len(entries))
	for _, e := range entries {
		out = append(out, e.item)
	}
	return out
}

var signalCatalog = []uiSignal{
	{Code: "TECH_STACK", Label: "Tech stack", Cat: "profile", Cost: "free"},
	{Code: "HIRING_ROLE", Label: "Hiring role", Cat: "profile", Cost: "free"},
	{Code: "FUNDING_ROUND", Label: "Funding round", Cat: "profile", Cost: "free"},
	{Code: "NO_SCHEMA_MARKUP", Label: "No schema markup", Cat: "profile", Cost: "free"},
	{Code: "BLOG_STALE", Label: "Blog stale", Cat: "profile", Cost: "free"},
	{Code: "BLOCKS_AI_CRAWLERS", Label: "Blocks AI crawlers", Cat: "profile", Cost: "free"},
	{Code: "AI_BUILT_APP", Label: "AI-built app", Cat: "profile", Cost: "free"},
	{Code: "INCUMBENT_AGENCY", Label: "Incumbent agency", Cat: "profile", Cost: "free"},
	{Code: "SERP_RANK", Label: "SERP rank", Cat: "discovery", Cost: "$0.006"},
	{Code: "MAPS_RANK", Label: "Maps rank", Cat: "discovery", Cost: "$0.002"},
	{Code: "REVIEW_RATING", Label: "Review rating", Cat: "discovery", Cost: "$0.002"},
}

func (s *Server) signals(ctx context.Context) []uiSignal {
	overrides := map[string]string{}
	_ = s.Store.GetSetting(ctx, "signals", &overrides)
	hits := s.Store.ObservationCounts(ctx)
	out := make([]uiSignal, 0, len(signalCatalog))
	for _, sig := range signalCatalog {
		status := "confirmed"
		if sig.Cost != "free" {
			status = "proposed"
		}
		if v, ok := overrides[sig.Code]; ok && v != "" {
			status = v
		}
		sig.Status = status
		sig.Hits = hits[sig.Code]
		out = append(out, sig)
	}
	return out
}

var integrationCatalog = []struct {
	Name, Label, Used, Env string
}{
	{"SERPER_API_KEY", "Serper — web search", "discovery", "SERPER_API_KEY"},
	{"ENRICH_API_KEY", "Enrich — people + verification", "leads, verify", "ENRICH_API_KEY"},
	{"ANTHROPIC_API_KEY", "Anthropic — writer + replies + assistant", "write, replies, chat", "ANTHROPIC_API_KEY"},
	{"OPENAI_API_KEY", "OpenAI — writer + replies + assistant", "write, replies, chat", "OPENAI_API_KEY"},
	{"COMMANDCODE_API_KEY", "CommandCode — writer + replies + assistant", "write, replies, chat", "COMMANDCODE_API_KEY"},
	// DataForSEO authenticates with a login and password pair; the login is the
	// stored secret and the password is entered with it.
	{"DATAFORSEO_LOGIN", "DataForSEO — SERP and keyword ranks", "signals, ranks", "DATAFORSEO_LOGIN"},
}

func (s *Server) integrations(ctx context.Context) []uiIntegration {
	tests := map[string]string{}
	_ = s.Store.GetSetting(ctx, "integration_tests", &tests)
	secrets := s.Store.SecretNames(ctx)
	out := make([]uiIntegration, 0, len(integrationCatalog))
	for _, i := range integrationCatalog {
		set := secrets[i.Name] || s.env(i.Env) != ""
		test := tests[i.Name]
		if test == "" {
			if set {
				test = "untested"
			} else {
				test = "not set"
			}
		}
		// A paired secret is only "set" when both halves exist.
		paired := TwoFieldSecrets[i.Name]
		if paired != "" {
			if i.Name == "DATAFORSEO_LOGIN" {
				l, p := dataforseo.NormalizeCredentials(
					s.Store.EnvOrSecret(ctx, "DATAFORSEO_LOGIN"),
					s.Store.EnvOrSecret(ctx, "DATAFORSEO_PASSWORD"),
				)
				set = l != "" && p != ""
			} else {
				set = set && (secrets[paired] || s.env(paired) != "")
			}
		}
		out = append(out, uiIntegration{
			Name: i.Name, Label: i.Label, Set: set, Test: test, Used: i.Used,
			Deletable: secrets[i.Name],
			PairField: paired,
		})
	}
	return out
}

// capabilities tells the dashboard which research tools are usable, so the
// chat can offer them instead of failing a turn.
func (s *Server) capabilities(ctx context.Context) uiCapabilities {
	secrets := s.Store.SecretNames(ctx)
	has := func(name, env string) bool { return secrets[name] || s.env(env) != "" }
	dfLogin, dfPassword := dataforseo.NormalizeCredentials(
		s.Store.EnvOrSecret(ctx, "DATAFORSEO_LOGIN"),
		s.Store.EnvOrSecret(ctx, "DATAFORSEO_PASSWORD"),
	)
	caps := uiCapabilities{
		Browser:    firstNonEmpty(s.BrowserName, "http"),
		Serper:     has("SERPER_API_KEY", "SERPER_API_KEY"),
		Enrich:     has("ENRICH_API_KEY", "ENRICH_API_KEY"),
		DataForSEO: dfLogin != "" && dfPassword != "",
	}
	// Report what actually booted, not what keys happen to exist: LLM_PROVIDER
	// may deliberately point at CommandCode while Anthropic is also configured.
	caps.LLM = s.ModelName
	caps.ChatEnabled = s.Assistant != nil && s.Assistant.Enabled()
	if choice := s.savedModel(ctx); choice.Provider != "" {
		caps.ModelProvider = choice.Provider
		caps.Model = choice.Model
	}
	return caps
}

func providerLabel(p string) string {
	switch p {
	case "gmail":
		return "Gmail"
	case "microsoft":
		return "Microsoft 365"
	case "smtp":
		return "SMTP"
	case "mock":
		return "Mock"
	default:
		return p
	}
}

func relTime(t time.Time, now time.Time) string {
	if t.IsZero() {
		return "now"
	}
	d := now.Sub(t)
	switch {
	case d < time.Minute:
		return "now"
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	case d < 7*24*time.Hour:
		return fmt.Sprintf("%dd", int(d.Hours()/24))
	default:
		return t.Format("Jan 2")
	}
}

func sendAtLabel(raw, status string, now time.Time) string {
	if status == "hold" {
		return "held"
	}
	t := store.ParseStamp(raw)
	if t.IsZero() {
		return "today"
	}
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	day := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
	switch {
	case day.Equal(today):
		return "today"
	case day.Equal(today.AddDate(0, 0, 1)):
		return "tomorrow"
	case day.Before(today):
		return "due"
	default:
		return t.Format("Jan 2")
	}
}

func shortDate(t time.Time) string {
	if t.IsZero() {
		return "now"
	}
	return t.Format("Jan 2")
}

func dateLabel(raw string) string {
	if raw == "" {
		return ""
	}
	t := store.ParseStamp(raw)
	if t.IsZero() {
		return ""
	}
	return t.Format("2006-01-02")
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
