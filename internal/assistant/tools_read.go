package assistant

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/oc-products/barney/internal/browser"
	"github.com/oc-products/barney/internal/domain"
	"github.com/oc-products/barney/internal/store"
)

// registerReadTools adds tools that make no writes.
func (a *Agent) registerReadTools() {
	a.Tools = append(a.Tools,
		Tool{
			Name:        "get_state",
			Description: "Read the current project, ICP, offers, counts, mailboxes, conversations and signal overrides.",
			Schema:      object(nil),
			ReadOnly:    true,
			Run:         a.toolGetState,
		},
		Tool{
			Name:        "browse_site",
			Description: "Render a public URL (Chrome when available) and return its visible text. Use for research on a company site.",
			Schema: object(map[string]any{
				"url": map[string]any{"type": "string", "description": "https URL to read"},
			}, "url"),
			ReadOnly: true,
			Run:      a.toolBrowseSite,
		},
		Tool{
			Name:        "search_web",
			Description: "Search the web (Serper). Use for finding companies that match the ICP.",
			Schema: object(map[string]any{
				"query": map[string]any{"type": "string"},
			}, "query"),
			ReadOnly: true,
			Run:      a.toolSearch,
		},
		Tool{
			Name:        "serp_rank",
			Description: "Paid Google SERP lookup (DataForSEO) for a keyword. Returns the ranking domains.",
			Schema: object(map[string]any{
				"keyword":  map[string]any{"type": "string"},
				"location": map[string]any{"type": "string", "description": "country name, default United States"},
			}, "keyword"),
			ReadOnly: true,
			Run:      a.toolSerpRank,
		},
		Tool{
			Name:        "list_companies",
			Description: "List discovered companies with score, status, signals and prospect counts.",
			Schema:      object(nil),
			ReadOnly:    true,
			Run:         a.toolListCompanies,
		},
		Tool{
			Name:        "get_company",
			Description: "Read one company's signals with evidence and its prospects, for grounding offers and sequences in research.",
			Schema: object(map[string]any{
				"company_id": map[string]any{"type": "string"},
				"domain":     map[string]any{"type": "string"},
			}),
			ReadOnly: true,
			Run:      a.toolGetCompany,
		},
		Tool{
			Name:        "list_drafts",
			Description: "List outbox drafts awaiting approval with subject, body, status, step and signal.",
			Schema:      object(nil),
			ReadOnly:    true,
			Run:         a.toolListDrafts,
		},
		Tool{
			Name:        "list_templates",
			Description: "List sequences with steps and enrolment counts.",
			Schema:      object(nil),
			ReadOnly:    true,
			Run:         a.toolListTemplates,
		},
		Tool{
			Name:        "list_suppressions",
			Description: "List email and domain entries on the do-not-contact suppression list.",
			Schema:      object(nil),
			ReadOnly:    true,
			Run:         a.toolListSuppressions,
		},
		Tool{
			Name:        "list_events",
			Description: "List recent audit events from Today, including items needing attention.",
			Schema: object(map[string]any{
				"limit": map[string]any{"type": "integer", "description": "number of events, default 30"},
			}),
			ReadOnly: true,
			Run:      a.toolListEvents,
		},
	)
}

func (a *Agent) toolGetState(ctx context.Context, _ ToolContext, _ json.RawMessage) (ToolResult, error) {
	icp, offers, setup, sending, product, _ := a.Store.Settings(ctx)
	project, _ := a.Store.ActiveProject(ctx)
	companies, _ := a.Store.ListCompanies(ctx)
	templates, _ := a.Store.ListTemplates(ctx)
	mailboxes, _ := a.Store.ListMailboxes(ctx)
	convos, _ := a.Store.Conversations(ctx)
	signals := map[string]string{}
	_ = a.Store.GetSetting(ctx, "signals", &signals)
	payload := map[string]any{
		"project":       map[string]string{"id": project.ID, "name": project.Name, "domain": project.Domain, "description": project.Description},
		"icp":           icp,
		"offers":        offers,
		"setup":         setup,
		"paused":        sending.Paused,
		"product":       product,
		"companies":     len(companies),
		"templates":     len(templates),
		"mailboxes":     len(mailboxes),
		"conversations": len(convos),
		"pending_jobs":  a.Store.PendingJobs(ctx),
		"drafts":        a.Store.DraftCount(ctx),
		"signals":       signals,
	}
	raw, _ := json.Marshal(payload)
	return ToolResult{Content: string(raw), Chips: []string{"state read"}}, nil
}

func (a *Agent) toolBrowseSite(ctx context.Context, _ ToolContext, input json.RawMessage) (ToolResult, error) {
	var in struct {
		URL string `json:"url"`
	}
	if err := json.Unmarshal(input, &in); err != nil {
		return ToolResult{}, fmt.Errorf("url required")
	}
	if a.Browser == nil {
		return ToolResult{}, fmt.Errorf("no renderer configured")
	}
	page, err := a.Browser.Render(ctx, in.URL, browser.Options{Timeout: 25_000_000_000})
	if err != nil {
		return ToolResult{}, err
	}
	text := visibleText(page.HTML)
	return ToolResult{
		Content: fmt.Sprintf("URL: %s\nTitle: %s\n\n%s", page.URL, page.Title, truncate(text, 6000)),
		Chips:   []string{"browsed " + hostOf(in.URL)},
	}, nil
}

func (a *Agent) toolSearch(ctx context.Context, _ ToolContext, input json.RawMessage) (ToolResult, error) {
	var in struct {
		Query string `json:"query"`
	}
	if err := json.Unmarshal(input, &in); err != nil || strings.TrimSpace(in.Query) == "" {
		return ToolResult{}, fmt.Errorf("query required")
	}
	if a.Search == nil {
		return ToolResult{}, fmt.Errorf("search is not configured")
	}
	if av, ok := a.Search.(interface{ Available() bool }); ok && !av.Available() {
		return ToolResult{}, fmt.Errorf("search is not configured")
	}
	results, err := a.Search.Search(ctx, in.Query)
	if err != nil {
		return ToolResult{}, err
	}
	raw, _ := json.Marshal(results)
	return ToolResult{Content: string(raw), Chips: []string{fmt.Sprintf("%d results", len(results))}}, nil
}

func (a *Agent) toolSerpRank(ctx context.Context, _ ToolContext, input json.RawMessage) (ToolResult, error) {
	var in struct {
		Keyword  string `json:"keyword"`
		Location string `json:"location"`
	}
	if err := json.Unmarshal(input, &in); err != nil || strings.TrimSpace(in.Keyword) == "" {
		return ToolResult{}, fmt.Errorf("keyword required")
	}
	if a.Ranks == nil || !a.Ranks.Available() {
		return ToolResult{}, fmt.Errorf("DataForSEO is not configured")
	}
	results, err := a.Ranks.OrganicSERP(ctx, in.Keyword, in.Location, "")
	if err != nil {
		return ToolResult{}, err
	}
	raw, _ := json.Marshal(results)
	return ToolResult{Content: string(raw), Chips: []string{fmt.Sprintf("%d ranked", len(results))}}, nil
}

func (a *Agent) toolListCompanies(ctx context.Context, _ ToolContext, _ json.RawMessage) (ToolResult, error) {
	companies, err := a.Store.ListCompanies(ctx)
	if err != nil {
		return ToolResult{}, err
	}
	type row struct {
		ID        string      `json:"id"`
		Name      string      `json:"name"`
		Domain    string      `json:"domain"`
		Size      int         `json:"size"`
		Geo       string      `json:"geo"`
		Score     int         `json:"score"`
		Status    string      `json:"status"`
		Signals   [][2]string `json:"signals"`
		Prospects int         `json:"prospects"`
	}
	out := make([]row, 0, len(companies))
	for _, c := range companies {
		prospects, _ := a.Store.ProspectsByCompany(ctx, c.ID)
		obs, _ := a.Store.Observations(ctx, c.ID)
		signals := make([][2]string, 0, len(obs))
		for _, o := range obs {
			value := o.Value
			if value == "" {
				value = o.Code
			}
			signals = append(signals, [2]string{o.Code, value})
		}
		out = append(out, row{
			ID: c.ID, Name: c.Name, Domain: c.Domain, Size: c.Size, Geo: c.Geo,
			Score: c.Score, Status: c.Status, Signals: signals, Prospects: len(prospects),
		})
	}
	raw, _ := json.Marshal(out)
	return ToolResult{Content: string(raw), Chips: []string{fmt.Sprintf("%d companies", len(out))}}, nil
}

func (a *Agent) toolGetCompany(ctx context.Context, _ ToolContext, input json.RawMessage) (ToolResult, error) {
	var in struct {
		CompanyID string `json:"company_id"`
		Domain    string `json:"domain"`
	}
	if err := json.Unmarshal(input, &in); err != nil {
		return ToolResult{}, err
	}
	var c store.Company
	var err error
	switch {
	case strings.TrimSpace(in.CompanyID) != "":
		c, err = a.Store.CompanyByID(ctx, strings.TrimSpace(in.CompanyID))
	case strings.TrimSpace(in.Domain) != "":
		d, ok := domain.NormalizeDomain(in.Domain)
		if !ok {
			return ToolResult{}, fmt.Errorf("not a usable domain: %q", in.Domain)
		}
		c, err = a.Store.CompanyByDomain(ctx, d)
	default:
		return ToolResult{}, fmt.Errorf("company_id or domain required")
	}
	if err != nil {
		return ToolResult{}, fmt.Errorf("company not found")
	}
	obs, _ := a.Store.Observations(ctx, c.ID)
	prospects, _ := a.Store.ProspectsByCompany(ctx, c.ID)
	signals := make([]map[string]any, 0, len(obs))
	for _, o := range obs {
		signals = append(signals, map[string]any{
			"code": o.Code, "value": o.Value, "confidence": o.Confidence,
			"evidence": o.Evidence, "observed_at": o.ObservedAt,
		})
	}
	people := make([]map[string]any, 0, len(prospects))
	for _, p := range prospects {
		people = append(people, map[string]any{
			"id": p.ID, "name": p.Name, "title": p.Title, "email": p.Email,
			"email_status": p.EmailStatus, "status": p.Status, "score": p.Score,
			"linkedin": p.LinkedIn,
		})
	}
	payload := map[string]any{
		"id": c.ID, "name": c.Name, "domain": c.Domain, "size": c.Size, "geo": c.Geo,
		"score": c.Score, "status": c.Status, "reason": c.Reason,
		"signals": signals, "prospects": people,
	}
	raw, _ := json.Marshal(payload)
	return ToolResult{Content: string(raw), Chips: []string{"company " + c.Domain}}, nil
}

func (a *Agent) toolListDrafts(ctx context.Context, _ ToolContext, _ json.RawMessage) (ToolResult, error) {
	rows, err := a.Store.OutboxForUI(ctx)
	if err != nil {
		return ToolResult{}, err
	}
	type row struct {
		ID         string `json:"id"`
		To         string `json:"to"`
		Email      string `json:"email"`
		Company    string `json:"company"`
		CampaignID string `json:"campaign_id"`
		Tpl        string `json:"template"`
		Subject    string `json:"subject"`
		Body       string `json:"body"`
		Status     string `json:"status"`
		Step       int    `json:"step"`
		Kind       string `json:"kind"`
		Signal     string `json:"signal"`
		Score      int    `json:"score"`
		SendAt     string `json:"send_at"`
	}
	out := make([]row, 0, len(rows))
	for _, o := range rows {
		out = append(out, row{
			ID: o.ID, To: o.ProspectName, Email: o.Email, Company: o.Company,
			CampaignID: o.CampaignID, Tpl: o.TemplateName, Subject: o.Subject,
			Body: truncate(o.Body, 1200), Status: o.Status, Step: o.Step,
			Kind: o.Kind, Signal: o.SignalCode, Score: o.Score, SendAt: o.SendAt,
		})
	}
	raw, _ := json.Marshal(out)
	return ToolResult{Content: string(raw), Chips: []string{fmt.Sprintf("%d drafts", len(out))}}, nil
}

func (a *Agent) toolListTemplates(ctx context.Context, _ ToolContext, _ json.RawMessage) (ToolResult, error) {
	tpls, err := a.Store.ListTemplates(ctx)
	if err != nil {
		return ToolResult{}, err
	}
	raw, _ := json.Marshal(tpls)
	return ToolResult{Content: string(raw), Chips: []string{fmt.Sprintf("%d templates", len(tpls))}}, nil
}

func (a *Agent) toolListSuppressions(ctx context.Context, _ ToolContext, _ json.RawMessage) (ToolResult, error) {
	rows, err := a.Store.ListSuppressions(ctx)
	if err != nil {
		return ToolResult{}, err
	}
	raw, _ := json.Marshal(rows)
	return ToolResult{Content: string(raw), Chips: []string{fmt.Sprintf("%d suppressions", len(rows))}}, nil
}

func (a *Agent) toolListEvents(ctx context.Context, _ ToolContext, input json.RawMessage) (ToolResult, error) {
	var in struct {
		Limit int `json:"limit"`
	}
	_ = json.Unmarshal(input, &in)
	if in.Limit <= 0 || in.Limit > 100 {
		in.Limit = 30
	}
	events, err := a.Store.RecentEvents(ctx, in.Limit)
	if err != nil {
		return ToolResult{}, err
	}
	type row struct {
		Kind     string `json:"kind"`
		Text     string `json:"text"`
		NeedsYou bool   `json:"needs_you"`
		At       string `json:"at"`
	}
	out := make([]row, 0, len(events))
	for _, e := range events {
		out = append(out, row{Kind: e.Kind, Text: e.Text, NeedsYou: e.NeedsYou, At: e.At})
	}
	raw, _ := json.Marshal(out)
	return ToolResult{Content: string(raw), Chips: []string{fmt.Sprintf("%d events", len(out))}}, nil
}

// ------------------------------------------------------------- helpers

func object(props map[string]any, required ...string) json.RawMessage {
	if props == nil {
		props = map[string]any{}
	}
	out := map[string]any{"type": "object", "properties": props}
	if len(required) > 0 {
		out["required"] = required
	}
	raw, _ := json.Marshal(out)
	return raw
}

func arraySchema(item map[string]any) map[string]any {
	return map[string]any{"type": "array", "items": map[string]any{"type": "object", "properties": item}}
}

// visibleText strips tags and scripts so the model sees prose, not markup.
func visibleText(html string) string {
	var b strings.Builder
	skip := 0
	for i := 0; i < len(html); {
		if strings.HasPrefix(html[i:], "<script") || strings.HasPrefix(html[i:], "<style") {
			skip = 1
		}
		if html[i] == '<' {
			end := strings.IndexByte(html[i:], '>')
			if end < 0 {
				break
			}
			tag := strings.ToLower(html[i : i+end+1])
			if strings.HasPrefix(tag, "</script") || strings.HasPrefix(tag, "</style") {
				skip = 0
			}
			// Block-level tags become spaces so words do not fuse.
			if strings.HasPrefix(tag, "<p") || strings.HasPrefix(tag, "<div") || strings.HasPrefix(tag, "<br") ||
				strings.HasPrefix(tag, "<li") || strings.HasPrefix(tag, "<h") || strings.HasPrefix(tag, "</") {
				b.WriteByte(' ')
			}
			i += end + 1
			continue
		}
		if skip == 0 {
			b.WriteByte(html[i])
		}
		i++
	}
	text := strings.Join(strings.Fields(b.String()), " ")
	return strings.NewReplacer("&amp;", "&", "&lt;", "<", "&gt;", ">", "&#39;", "'", "&quot;", `"`, "&nbsp;", " ").Replace(text)
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

func hostOf(raw string) string {
	raw = strings.TrimPrefix(strings.TrimPrefix(raw, "https://"), "http://")
	if i := strings.IndexAny(raw, "/?#"); i >= 0 {
		raw = raw[:i]
	}
	return raw
}
