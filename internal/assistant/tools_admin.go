package assistant

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/oc-products/barney/internal/domain"
	"github.com/oc-products/barney/internal/enrich"
	"github.com/oc-products/barney/internal/mail"
	"github.com/oc-products/barney/internal/service"
	"github.com/oc-products/barney/internal/store"
)

// registerAdminTools adds tools covering the dashboard's admin actions. They
// never expose keys, models, raw SQL, project creation/deletion, or direct
// email sending.
func (a *Agent) registerAdminTools() {
	a.Tools = append(a.Tools,
		Tool{
			Name:        "apply_setup",
			Description: "Apply ICP, offers and product line together, save the project domain and create placeholder sequences for enabled offers.",
			Schema: object(map[string]any{
				"domain": map[string]any{"type": "string"},
				"icp": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"industries": map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
						"size":       map[string]any{"type": "string"},
						"titles":     map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
						"geo":        map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
						"triggers":   map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
						"exclude":    map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
					},
				},
				"offers": arraySchema(map[string]any{
					"id":     map[string]any{"type": "string"},
					"name":   map[string]any{"type": "string"},
					"on":     map[string]any{"type": "boolean"},
					"angle":  map[string]any{"type": "string"},
					"signal": map[string]any{"type": "string"},
					"proof":  map[string]any{"type": "string"},
					"cta":    map[string]any{"type": "string"},
				}),
				"product_text": map[string]any{"type": "string"},
			}, "icp", "offers", "product_text"),
			Run: a.toolApplySetup,
		},
		Tool{
			Name:        "analyse_site",
			Description: "Analyse a site homepage and draft ICP, offers and product line without saving anything. Uses the browser and site data source.",
			Schema: object(map[string]any{
				"domain": map[string]any{"type": "string", "description": "domain or URL to analyse"},
			}, "domain"),
			ReadOnly: true,
			Run:      a.toolAnalyseSite,
		},
		Tool{
			Name:        "list_projects",
			Description: "List projects with their id, name, domain, description and active state.",
			Schema:      object(nil),
			ReadOnly:    true,
			Run:         a.toolListProjects,
		},
		Tool{
			Name:        "list_mailboxes",
			Description: "List sending mailboxes with id, email, provider, status, daily cap and warmup day. Never returns credentials.",
			Schema:      object(nil),
			ReadOnly:    true,
			Run:         a.toolListMailboxes,
		},
		Tool{
			Name:        "list_conversations",
			Description: "List reply conversations with prospect, company, intent, status, snooze date and recent messages.",
			Schema:      object(nil),
			ReadOnly:    true,
			Run:         a.toolListConversations,
		},
		Tool{
			Name:        "ranked_keywords",
			Description: "DataForSEO ranked keywords for a domain with search volume and position.",
			Schema: object(map[string]any{
				"domain": map[string]any{"type": "string", "description": "domain to look up"},
				"limit":  map[string]any{"type": "integer", "description": "number of keywords, default 20"},
			}, "domain"),
			ReadOnly: true,
			Run:      a.toolRankedKeywords,
		},
		Tool{
			Name:        "verify_email",
			Description: "Verify an email address with Enrich and return deliverability status and confidence.",
			Schema: object(map[string]any{
				"email": map[string]any{"type": "string"},
			}, "email"),
			ReadOnly: true,
			Run:      a.toolVerifyEmail,
		},
		Tool{
			Name:        "set_agent_prompt",
			Description: "Replace the assistant's operator-edited base system prompt. Empty text resets to the default prompt.",
			Schema: object(map[string]any{
				"text": map[string]any{"type": "string"},
			}, "text"),
			Run: a.toolSetAgentPrompt,
		},
		Tool{
			Name:        "complete_setup",
			Description: "Mark the setup wizard complete.",
			Schema:      object(nil),
			Run:         a.toolCompleteSetup,
		},
		Tool{
			Name:        "discover_companies",
			Description: "Queue a discovery run to find new companies matching the active ICP.",
			Schema:      object(nil),
			Run:         a.toolDiscoverCompanies,
		},
		Tool{
			Name:        "import_companies",
			Description: "Import companies from a newline, comma or semicolon separated list of domains.",
			Schema: object(map[string]any{
				"text": map[string]any{"type": "string", "description": "domains separated by newlines, commas or semicolons"},
			}, "text"),
			Run: a.toolImportCompanies,
		},
		Tool{
			Name:        "enrich_company",
			Description: "Find contacts and verify email addresses for a company using Enrich; returns new people found and verified.",
			Schema: object(map[string]any{
				"company_id": map[string]any{"type": "string"},
				"domain":     map[string]any{"type": "string"},
			}),
			Run: a.toolEnrichCompany,
		},
		Tool{
			Name:        "set_campaign_status",
			Description: "Set a campaign or sequence running state to active or paused.",
			Schema: object(map[string]any{
				"id":     map[string]any{"type": "string", "description": "campaign or template id"},
				"status": map[string]any{"type": "string", "enum": []string{"active", "paused"}},
			}, "id", "status"),
			Run: a.toolSetCampaignStatus,
		},
		Tool{
			Name:        "edit_draft",
			Description: "Edit the subject and/or body of a pending outbox draft.",
			Schema: object(map[string]any{
				"id":      map[string]any{"type": "string"},
				"subject": map[string]any{"type": "string"},
				"body":    map[string]any{"type": "string"},
			}, "id"),
			Run: a.toolEditDraft,
		},
		Tool{
			Name:        "approve_drafts",
			Description: "Approve pending drafts so they queue for the sender. Requires explicit ids, a campaign_id, or all=true; approval never sends immediately.",
			Schema: object(map[string]any{
				"ids":         map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
				"campaign_id": map[string]any{"type": "string"},
				"all":         map[string]any{"type": "boolean"},
			}),
			Run: a.toolApproveDrafts,
		},
		Tool{
			Name:        "reject_drafts",
			Description: "Reject or cancel pending drafts by id.",
			Schema: object(map[string]any{
				"ids": map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
				"id":  map[string]any{"type": "string"},
			}),
			Run: a.toolRejectDrafts,
		},
		Tool{
			Name:        "snooze_conversation",
			Description: "Snooze a reply conversation for a number of days.",
			Schema: object(map[string]any{
				"conversation_id": map[string]any{"type": "string"},
				"days":            map[string]any{"type": "integer"},
			}, "conversation_id"),
			Run: a.toolSnoozeConversation,
		},
		Tool{
			Name:        "suppress_contact",
			Description: "Add an email or domain to the do-not-contact suppression list, optionally closing its conversation.",
			Schema: object(map[string]any{
				"value":           map[string]any{"type": "string"},
				"kind":            map[string]any{"type": "string", "enum": []string{"email", "domain"}},
				"reason":          map[string]any{"type": "string"},
				"conversation_id": map[string]any{"type": "string"},
			}, "value"),
			Run: a.toolSuppressContact,
		},
		Tool{
			Name:        "set_paused",
			Description: "Pause or resume all outreach work with the global kill switch.",
			Schema: object(map[string]any{
				"paused": map[string]any{"type": "boolean"},
				"reason": map[string]any{"type": "string"},
			}, "paused"),
			Run: a.toolSetPaused,
		},
		Tool{
			Name:        "test_mailbox",
			Description: "Test SMTP and IMAP login for a mailbox by id or email and record the DMARC check result.",
			Schema: object(map[string]any{
				"id":    map[string]any{"type": "string"},
				"email": map[string]any{"type": "string"},
			}),
			Run: a.toolTestMailbox,
		},
		Tool{
			Name:        "switch_project",
			Description: "Activate another project by id. Use only when the operator explicitly asks to switch projects.",
			Schema: object(map[string]any{
				"project_id": map[string]any{"type": "string"},
			}, "project_id"),
			Run: a.toolSwitchProject,
		},
		Tool{
			Name:        "create_backup",
			Description: "Create a local database backup snapshot and return its path.",
			Schema:      object(nil),
			Run:         a.toolCreateBackup,
		},
		Tool{
			Name:        "export_backup",
			Description: "Write an exported .tar.gz backup archive to the local backups directory and return its path.",
			Schema:      object(nil),
			Run:         a.toolExportBackup,
		},
		Tool{
			Name:        "export_data",
			Description: "Export companies, prospects and outbox rows as CSV text.",
			Schema:      object(nil),
			ReadOnly:    true,
			Run:         a.toolExportData,
		},
		Tool{
			Name:        "restore_backup",
			Description: "Restore an exported .tar.gz backup archive (base64-encoded) after the operator explicitly asks to replace local data.",
			Schema: object(map[string]any{
				"archive_base64": map[string]any{"type": "string"},
			}, "archive_base64"),
			Run: a.toolRestoreBackup,
		},
	)
}

func (a *Agent) toolApplySetup(ctx context.Context, _ ToolContext, input json.RawMessage) (ToolResult, error) {
	var in struct {
		Domain      string       `json:"domain"`
		ICP         store.ICP    `json:"icp"`
		Offers      []offerInput `json:"offers"`
		ProductText string       `json:"product_text"`
	}
	if err := json.Unmarshal(input, &in); err != nil {
		return ToolResult{}, fmt.Errorf("invalid setup: %w", err)
	}
	offers, err := normalizeOffers(offerInputsToOffers(in.Offers))
	if err != nil {
		return ToolResult{}, err
	}
	if err := a.Svc.ApplyICP(ctx, service.ApplyInput{
		Domain: in.Domain, ICP: in.ICP, Offers: offers, ProductText: in.ProductText,
	}); err != nil {
		return ToolResult{}, err
	}
	return ToolResult{Content: fmt.Sprintf("Setup applied: %d offers saved.", len(offers)), Chips: []string{"setup applied"}}, nil
}

func (a *Agent) toolAnalyseSite(ctx context.Context, _ ToolContext, input json.RawMessage) (ToolResult, error) {
	var in struct {
		Domain string `json:"domain"`
	}
	if err := json.Unmarshal(input, &in); err != nil || strings.TrimSpace(in.Domain) == "" {
		return ToolResult{}, fmt.Errorf("domain required")
	}
	d, ok := domain.NormalizeDomain(in.Domain)
	if !ok {
		return ToolResult{}, fmt.Errorf("not a usable domain: %q", in.Domain)
	}
	draft, err := a.Svc.AnalyseSite(ctx, d, true)
	if err != nil {
		return ToolResult{}, err
	}
	raw, _ := json.Marshal(draft)
	return ToolResult{Content: string(raw), Chips: []string{"site analysed " + d}}, nil
}

func (a *Agent) toolListProjects(ctx context.Context, _ ToolContext, _ json.RawMessage) (ToolResult, error) {
	projects, err := a.Store.ListProjects(ctx)
	if err != nil {
		return ToolResult{}, err
	}
	type row struct {
		ID          string `json:"id"`
		Name        string `json:"name"`
		Domain      string `json:"domain"`
		Description string `json:"description"`
		Active      bool   `json:"active"`
	}
	out := make([]row, 0, len(projects))
	for _, p := range projects {
		out = append(out, row{ID: p.ID, Name: p.Name, Domain: p.Domain, Description: p.Description, Active: p.Active})
	}
	raw, _ := json.Marshal(out)
	return ToolResult{Content: string(raw), Chips: []string{fmt.Sprintf("%d projects", len(out))}}, nil
}

func (a *Agent) toolListMailboxes(ctx context.Context, _ ToolContext, _ json.RawMessage) (ToolResult, error) {
	boxes, err := a.Store.ListMailboxes(ctx)
	if err != nil {
		return ToolResult{}, err
	}
	type row struct {
		ID       string `json:"id"`
		Email    string `json:"email"`
		Provider string `json:"provider"`
		DailyCap int    `json:"daily_cap"`
		Warmup   int    `json:"warmup_day"`
		Status   string `json:"status"`
		DMARC    bool   `json:"dmarc"`
	}
	out := make([]row, 0, len(boxes))
	for _, m := range boxes {
		out = append(out, row{ID: m.ID, Email: m.Email, Provider: m.Provider, DailyCap: m.DailyCap, Warmup: m.WarmupDay, Status: m.Status, DMARC: m.DMARC})
	}
	raw, _ := json.Marshal(out)
	return ToolResult{Content: string(raw), Chips: []string{fmt.Sprintf("%d mailboxes", len(out))}}, nil
}

func (a *Agent) toolListConversations(ctx context.Context, _ ToolContext, _ json.RawMessage) (ToolResult, error) {
	convos, err := a.Store.Conversations(ctx)
	if err != nil {
		return ToolResult{}, err
	}
	type inbound struct {
		From    string `json:"from"`
		Subject string `json:"subject"`
		Body    string `json:"body"`
		Kind    string `json:"kind"`
		At      string `json:"received_at"`
	}
	type outbound struct {
		Subject string `json:"subject"`
		Body    string `json:"body"`
		At      string `json:"sent_at"`
	}
	type row struct {
		ID           string     `json:"id"`
		ProspectID   string     `json:"prospect_id"`
		Prospect     string     `json:"prospect"`
		Email        string     `json:"email"`
		Company      string     `json:"company"`
		Intent       string     `json:"intent"`
		Status       string     `json:"status"`
		SnoozedUntil string     `json:"snoozed_until"`
		Draft        string     `json:"draft,omitempty"`
		Messages     []inbound  `json:"messages,omitempty"`
		Sent         []outbound `json:"sent,omitempty"`
	}
	out := make([]row, 0, len(convos))
	for _, c := range convos {
		r := row{ID: c.ID, ProspectID: c.ProspectID, Intent: c.LastIntent, Status: c.Status, SnoozedUntil: c.SnoozedUntil}
		if p, err := a.Store.ProspectByID(ctx, c.ProspectID); err == nil {
			r.Prospect, r.Email = p.Name, p.Email
		}
		if co, err := a.Store.CompanyByID(ctx, c.CompanyID); err == nil {
			r.Company = co.Name
		}
		if d, err := a.Store.LatestReplyDraft(ctx, c.ProspectID); err == nil {
			r.Draft = d.Body
		}
		msgs, _ := a.Store.InboundForProspect(ctx, c.ProspectID, 3)
		for _, m := range msgs {
			r.Messages = append(r.Messages, inbound{From: m.From, Subject: m.Subject, Body: truncate(m.Body, 600), Kind: m.Kind, At: m.ReceivedAt})
		}
		sent, _ := a.Store.SentForProspect(ctx, c.ProspectID, 3)
		for _, m := range sent {
			r.Sent = append(r.Sent, outbound{Subject: m.Subject, Body: truncate(m.Body, 600), At: m.SentAt})
		}
		out = append(out, r)
	}
	raw, _ := json.Marshal(out)
	return ToolResult{Content: string(raw), Chips: []string{fmt.Sprintf("%d conversations", len(out))}}, nil
}

func (a *Agent) toolRankedKeywords(ctx context.Context, _ ToolContext, input json.RawMessage) (ToolResult, error) {
	var in struct {
		Domain string `json:"domain"`
		Limit  int    `json:"limit"`
	}
	if err := json.Unmarshal(input, &in); err != nil || strings.TrimSpace(in.Domain) == "" {
		return ToolResult{}, fmt.Errorf("domain required")
	}
	if a.Ranks == nil {
		return ToolResult{}, fmt.Errorf("DataForSEO is not configured")
	}
	rk, ok := a.Ranks.(RankedKeywordSearcher)
	if !ok || !rk.Available() {
		return ToolResult{}, fmt.Errorf("DataForSEO ranked keywords are not configured")
	}
	d, ok := domain.NormalizeDomain(in.Domain)
	if !ok {
		return ToolResult{}, fmt.Errorf("not a usable domain: %q", in.Domain)
	}
	if in.Limit <= 0 || in.Limit > 100 {
		in.Limit = 20
	}
	rows, err := rk.RankedKeywords(ctx, d, in.Limit)
	if err != nil {
		return ToolResult{}, err
	}
	raw, _ := json.Marshal(rows)
	return ToolResult{Content: string(raw), Chips: []string{fmt.Sprintf("%d keywords", len(rows))}}, nil
}

func (a *Agent) toolVerifyEmail(ctx context.Context, _ ToolContext, input json.RawMessage) (ToolResult, error) {
	var in struct {
		Email string `json:"email"`
	}
	if err := json.Unmarshal(input, &in); err != nil {
		return ToolResult{}, fmt.Errorf("email required")
	}
	email := domain.NormalizeEmail(in.Email)
	if !domain.ValidEmail(email) {
		return ToolResult{}, fmt.Errorf("valid email required")
	}
	if a.People == nil {
		return ToolResult{}, fmt.Errorf("Enrich is not configured")
	}
	if av, ok := a.People.(interface{ Available() bool }); ok && !av.Available() {
		return ToolResult{}, fmt.Errorf("Enrich is not configured")
	}
	v, err := a.People.Validate(ctx, email)
	if err != nil {
		return ToolResult{}, err
	}
	emailStatus, prospectStatus := enrich.VerifyStatus(v.Result, v.Status)
	payload := map[string]any{
		"email": email, "result": v.Result, "status": v.Status, "confidence": v.Confidence,
		"email_status": emailStatus, "prospect_status": prospectStatus,
	}
	raw, _ := json.Marshal(payload)
	return ToolResult{Content: string(raw), Chips: []string{"verified " + emailStatus}}, nil
}

func snapshotSetting(ctx context.Context, st *store.Store, key string) any {
	raw, err := st.SettingsRaw(ctx, key)
	if err != nil || strings.TrimSpace(raw) == "" {
		return ""
	}
	return json.RawMessage(raw)
}

func (a *Agent) toolSetAgentPrompt(ctx context.Context, tc ToolContext, input json.RawMessage) (ToolResult, error) {
	var in struct {
		Text *string `json:"text"`
	}
	if err := json.Unmarshal(input, &in); err != nil || in.Text == nil {
		return ToolResult{}, fmt.Errorf("text required")
	}
	before := snapshotSetting(ctx, a.Store, AgentPromptKey)
	undoID, err := a.Store.RecordUndo(ctx, tc.MessageID, "agent_prompt", AgentPromptKey, before)
	if err != nil {
		return ToolResult{}, err
	}
	text := strings.TrimSpace(*in.Text)
	if err := a.Store.SetSetting(ctx, AgentPromptKey, text); err != nil {
		return ToolResult{}, err
	}
	a.Store.AddEvent(ctx, "settings", "agent prompt updated", false)
	msg := "Agent prompt updated."
	if text == "" {
		msg = "Agent prompt reset to the default."
	}
	return ToolResult{Content: msg, Chips: []string{"agent prompt updated"}, UndoID: undoID}, nil
}

func (a *Agent) toolCompleteSetup(ctx context.Context, tc ToolContext, _ json.RawMessage) (ToolResult, error) {
	before := snapshotSetting(ctx, a.Store, "setup")
	undoID, err := a.Store.RecordUndo(ctx, tc.MessageID, "setup", "setup", before)
	if err != nil {
		return ToolResult{}, err
	}
	if err := a.Svc.CompleteSetup(ctx); err != nil {
		return ToolResult{}, err
	}
	return ToolResult{Content: "Setup marked complete.", Chips: []string{"setup complete"}, UndoID: undoID}, nil
}

func (a *Agent) toolDiscoverCompanies(ctx context.Context, _ ToolContext, _ json.RawMessage) (ToolResult, error) {
	job, err := a.Svc.Discover(ctx)
	if errors.Is(err, store.ErrJobExists) {
		return ToolResult{Content: "Discovery is already queued.", Chips: []string{"discovery queued"}}, nil
	}
	if err != nil {
		return ToolResult{}, err
	}
	raw, _ := json.Marshal(map[string]any{"job_id": job.ID, "status": job.Status})
	return ToolResult{Content: string(raw), Chips: []string{"discovery queued"}}, nil
}

func (a *Agent) toolImportCompanies(ctx context.Context, _ ToolContext, input json.RawMessage) (ToolResult, error) {
	var in struct {
		Text    string   `json:"text"`
		Domains []string `json:"domains"`
	}
	if err := json.Unmarshal(input, &in); err != nil {
		return ToolResult{}, err
	}
	text := in.Text
	if len(in.Domains) > 0 {
		text = strings.Join(in.Domains, "\n")
	}
	if strings.TrimSpace(text) == "" {
		return ToolResult{}, fmt.Errorf("text or domains required")
	}
	imported, skipped := a.Svc.ImportDomains(ctx, text)
	payload := map[string]any{"imported": imported, "skipped": skipped}
	raw, _ := json.Marshal(payload)
	return ToolResult{Content: string(raw), Chips: []string{fmt.Sprintf("%d imported", imported)}, Extra: payload}, nil
}

func (a *Agent) toolEnrichCompany(ctx context.Context, _ ToolContext, input json.RawMessage) (ToolResult, error) {
	var in struct {
		CompanyID string `json:"company_id"`
		Domain    string `json:"domain"`
	}
	if err := json.Unmarshal(input, &in); err != nil {
		return ToolResult{}, err
	}
	companyID := strings.TrimSpace(in.CompanyID)
	if companyID == "" {
		if strings.TrimSpace(in.Domain) == "" {
			return ToolResult{}, fmt.Errorf("company_id or domain required")
		}
		d, ok := domain.NormalizeDomain(in.Domain)
		if !ok {
			return ToolResult{}, fmt.Errorf("not a usable domain: %q", in.Domain)
		}
		c, err := a.Store.CompanyByDomain(ctx, d)
		if err != nil {
			return ToolResult{}, fmt.Errorf("company not found for %s", d)
		}
		companyID = c.ID
	}
	if a.Enricher == nil {
		return ToolResult{}, fmt.Errorf("Enrich is not configured")
	}
	found, verified, err := a.Enricher.EnrichCompany(ctx, companyID)
	if err != nil {
		if errors.Is(err, enrich.ErrNotConfigured) {
			return ToolResult{}, fmt.Errorf("Enrich is not configured")
		}
		return ToolResult{}, err
	}
	payload := map[string]any{"found": found, "verified": verified}
	raw, _ := json.Marshal(payload)
	return ToolResult{Content: string(raw), Chips: []string{fmt.Sprintf("%d contacts found", found)}, Extra: payload}, nil
}

func (a *Agent) toolSetCampaignStatus(ctx context.Context, _ ToolContext, input json.RawMessage) (ToolResult, error) {
	var in struct {
		ID     string `json:"id"`
		Status string `json:"status"`
	}
	if err := json.Unmarshal(input, &in); err != nil || strings.TrimSpace(in.ID) == "" {
		return ToolResult{}, fmt.Errorf("id required")
	}
	if err := a.Svc.SetCampaignStatus(ctx, in.ID, in.Status); err != nil {
		return ToolResult{}, err
	}
	return ToolResult{Content: "Campaign status set to " + in.Status + ".", Chips: []string{"campaign " + in.Status}}, nil
}

func (a *Agent) toolEditDraft(ctx context.Context, _ ToolContext, input json.RawMessage) (ToolResult, error) {
	var in struct {
		ID      string `json:"id"`
		Subject string `json:"subject"`
		Body    string `json:"body"`
	}
	if err := json.Unmarshal(input, &in); err != nil || strings.TrimSpace(in.ID) == "" {
		return ToolResult{}, fmt.Errorf("id required")
	}
	if strings.TrimSpace(in.Subject) == "" && strings.TrimSpace(in.Body) == "" {
		return ToolResult{}, fmt.Errorf("subject or body required")
	}
	if err := a.Svc.EditDraft(ctx, in.ID, in.Subject, in.Body); err != nil {
		return ToolResult{}, err
	}
	return ToolResult{Content: "Draft " + in.ID + " updated.", Chips: []string{"draft updated"}}, nil
}

func (a *Agent) toolApproveDrafts(ctx context.Context, _ ToolContext, input json.RawMessage) (ToolResult, error) {
	var in struct {
		IDs        []string `json:"ids"`
		CampaignID string   `json:"campaign_id"`
		All        bool     `json:"all"`
	}
	if err := json.Unmarshal(input, &in); err != nil {
		return ToolResult{}, err
	}
	approved := 0
	var failures []string
	switch {
	case len(in.IDs) > 0:
		for _, id := range in.IDs {
			if err := a.Store.ApproveOutbox(ctx, strings.TrimSpace(id)); err != nil {
				failures = append(failures, id+": "+err.Error())
				continue
			}
			approved++
		}
		if approved == 0 && len(failures) > 0 {
			return ToolResult{}, fmt.Errorf("approve failed: %s", strings.Join(failures, "; "))
		}
	case in.CampaignID != "":
		n, err := a.Store.BulkApprove(ctx, in.CampaignID)
		if err != nil {
			return ToolResult{}, err
		}
		approved = n
	case in.All:
		n, err := a.Store.BulkApprove(ctx, "")
		if err != nil {
			return ToolResult{}, err
		}
		approved = n
	default:
		return ToolResult{}, fmt.Errorf("ids, campaign_id, or all=true required")
	}
	a.Store.AddEvent(ctx, "approve", fmt.Sprintf("%d drafts approved", approved), false)
	content := fmt.Sprintf("Approved %d drafts for sending.", approved)
	if len(failures) > 0 {
		content += " Failed: " + strings.Join(failures, "; ")
	}
	return ToolResult{Content: content, Chips: []string{fmt.Sprintf("%d approved", approved)}}, nil
}

func (a *Agent) toolRejectDrafts(ctx context.Context, _ ToolContext, input json.RawMessage) (ToolResult, error) {
	var in struct {
		IDs []string `json:"ids"`
		ID  string   `json:"id"`
	}
	if err := json.Unmarshal(input, &in); err != nil {
		return ToolResult{}, err
	}
	ids := append([]string{}, in.IDs...)
	if strings.TrimSpace(in.ID) != "" {
		ids = append(ids, in.ID)
	}
	if len(ids) == 0 {
		return ToolResult{}, fmt.Errorf("ids or id required")
	}
	n, err := a.Svc.BulkReject(ctx, ids)
	if err != nil {
		return ToolResult{}, err
	}
	return ToolResult{Content: fmt.Sprintf("Rejected %d drafts.", n), Chips: []string{fmt.Sprintf("%d rejected", n)}}, nil
}

func (a *Agent) toolSnoozeConversation(ctx context.Context, _ ToolContext, input json.RawMessage) (ToolResult, error) {
	var in struct {
		ConversationID string `json:"conversation_id"`
		Days           int    `json:"days"`
	}
	if err := json.Unmarshal(input, &in); err != nil || strings.TrimSpace(in.ConversationID) == "" {
		return ToolResult{}, fmt.Errorf("conversation_id required")
	}
	if err := a.Svc.Snooze(ctx, in.ConversationID, in.Days); err != nil {
		return ToolResult{}, err
	}
	return ToolResult{Content: "Conversation snoozed.", Chips: []string{"conversation snoozed"}}, nil
}

func (a *Agent) toolSuppressContact(ctx context.Context, _ ToolContext, input json.RawMessage) (ToolResult, error) {
	var in struct {
		Value          string `json:"value"`
		Kind           string `json:"kind"`
		Reason         string `json:"reason"`
		ConversationID string `json:"conversation_id"`
	}
	if err := json.Unmarshal(input, &in); err != nil || strings.TrimSpace(in.Value) == "" {
		return ToolResult{}, fmt.Errorf("value required")
	}
	if err := a.Svc.Suppress(ctx, in.Value, in.Kind, in.Reason, in.ConversationID); err != nil {
		return ToolResult{}, err
	}
	return ToolResult{Content: in.Value + " suppressed.", Chips: []string{"contact suppressed"}}, nil
}

func (a *Agent) toolSetPaused(ctx context.Context, tc ToolContext, input json.RawMessage) (ToolResult, error) {
	var in struct {
		Paused *bool  `json:"paused"`
		Reason string `json:"reason"`
	}
	if err := json.Unmarshal(input, &in); err != nil || in.Paused == nil {
		return ToolResult{}, fmt.Errorf("paused boolean required")
	}
	before := snapshotSetting(ctx, a.Store, "sending")
	undoID, err := a.Store.RecordUndo(ctx, tc.MessageID, "sending", "sending", before)
	if err != nil {
		return ToolResult{}, err
	}
	if err := a.Svc.Pause(ctx, *in.Paused, in.Reason); err != nil {
		return ToolResult{}, err
	}
	state := "resumed"
	if *in.Paused {
		state = "paused"
	}
	return ToolResult{Content: "Outreach " + state + ".", Chips: []string{"outreach " + state}, UndoID: undoID}, nil
}

func (a *Agent) toolTestMailbox(ctx context.Context, _ ToolContext, input json.RawMessage) (ToolResult, error) {
	var in struct {
		ID    string `json:"id"`
		Email string `json:"email"`
	}
	_ = json.Unmarshal(input, &in)
	var mb store.Mailbox
	var err error
	if strings.TrimSpace(in.ID) != "" {
		mb, err = a.Store.MailboxByID(ctx, strings.TrimSpace(in.ID))
	} else if strings.TrimSpace(in.Email) != "" {
		boxes, listErr := a.Store.ListMailboxes(ctx)
		if listErr != nil {
			return ToolResult{}, listErr
		}
		email := domain.NormalizeEmail(in.Email)
		for _, b := range boxes {
			if b.Email == email {
				mb = b
				err = nil
				break
			}
		}
		if mb.ID == "" {
			return ToolResult{}, fmt.Errorf("mailbox not found")
		}
	} else {
		return ToolResult{}, fmt.Errorf("id or email required")
	}
	if err != nil {
		return ToolResult{}, fmt.Errorf("mailbox not found")
	}
	if a.Mail == nil {
		return ToolResult{}, fmt.Errorf("mail service unavailable")
	}
	if err := a.Mail.Test(ctx, mb); err != nil {
		_ = a.Store.UpdateMailboxCheck(ctx, mb.ID, "bad", mb.DMARC, err.Error())
		a.Store.AddEvent(ctx, "mailbox", mb.Email+" · test failed: "+err.Error(), false)
		return ToolResult{}, err
	}
	dmarc := mail.CheckDMARC(ctx, domain.DomainOf(mb.Email))
	_ = a.Store.UpdateMailboxCheck(ctx, mb.ID, "ok", dmarc, "")
	text := mb.Email + " · SMTP and IMAP login ok"
	if dmarc {
		text += " · DMARC ok"
	} else {
		text += " · DMARC missing"
	}
	a.Store.AddEvent(ctx, "mailbox", text, false)
	payload := map[string]any{"ok": true, "email": mb.Email, "dmarc": dmarc}
	raw, _ := json.Marshal(payload)
	return ToolResult{Content: string(raw), Chips: []string{"mailbox tested"}}, nil
}

func (a *Agent) toolSwitchProject(ctx context.Context, _ ToolContext, input json.RawMessage) (ToolResult, error) {
	var in struct {
		ProjectID string `json:"project_id"`
		ID        string `json:"id"`
	}
	if err := json.Unmarshal(input, &in); err != nil {
		return ToolResult{}, err
	}
	id := strings.TrimSpace(in.ProjectID)
	if id == "" {
		id = strings.TrimSpace(in.ID)
	}
	if id == "" {
		return ToolResult{}, fmt.Errorf("project_id required")
	}
	p, err := a.Svc.SwitchProject(ctx, id)
	if err != nil {
		return ToolResult{}, fmt.Errorf("project not found")
	}
	raw, _ := json.Marshal(map[string]any{"id": p.ID, "name": p.Name, "domain": p.Domain, "active": p.Active})
	return ToolResult{Content: string(raw), Chips: []string{"switched to " + p.Name}}, nil
}

func (a *Agent) toolCreateBackup(ctx context.Context, _ ToolContext, _ json.RawMessage) (ToolResult, error) {
	path, err := a.Svc.Backup(ctx)
	if err != nil {
		return ToolResult{}, err
	}
	raw, _ := json.Marshal(map[string]any{"ok": true, "path": path})
	return ToolResult{Content: string(raw), Chips: []string{"backup created"}}, nil
}

func (a *Agent) toolExportBackup(ctx context.Context, _ ToolContext, _ json.RawMessage) (ToolResult, error) {
	dir := filepath.Join(filepath.Dir(a.Store.Path), "backups")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return ToolResult{}, err
	}
	path := filepath.Join(dir, "barney-backup-"+time.Now().UTC().Format("20060102-150405")+"-"+domain.NewID("b")+".tar.gz")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return ToolResult{}, err
	}
	exportErr := a.Store.ExportBackup(ctx, f)
	closeErr := f.Close()
	if exportErr != nil {
		_ = os.Remove(path)
		return ToolResult{}, exportErr
	}
	if closeErr != nil {
		_ = os.Remove(path)
		return ToolResult{}, closeErr
	}
	info, err := os.Stat(path)
	if err != nil {
		return ToolResult{}, err
	}
	raw, _ := json.Marshal(map[string]any{"ok": true, "path": path, "bytes": info.Size()})
	return ToolResult{Content: string(raw), Chips: []string{"backup exported"}}, nil
}

func (a *Agent) toolExportData(ctx context.Context, _ ToolContext, _ json.RawMessage) (ToolResult, error) {
	var buf strings.Builder
	w := csv.NewWriter(&buf)
	_ = w.Write([]string{"type", "company", "domain", "person", "title", "email", "status", "subject"})
	companies, _ := a.Store.ListCompanies(ctx)
	for _, co := range companies {
		_ = w.Write([]string{"company", co.Name, co.Domain, "", "", "", fmt.Sprint(co.Score), ""})
		prospects, _ := a.Store.ProspectsByCompany(ctx, co.ID)
		for _, p := range prospects {
			_ = w.Write([]string{"prospect", co.Name, co.Domain, p.Name, p.Title, p.Email, p.EmailStatus, ""})
		}
	}
	rows, _ := a.Store.OutboxForUI(ctx)
	for _, o := range rows {
		_ = w.Write([]string{"outbox", o.Company, "", o.ProspectName, "", o.Email, o.Status, o.Subject})
	}
	w.Flush()
	if err := w.Error(); err != nil {
		return ToolResult{}, err
	}
	return ToolResult{Content: truncate(buf.String(), 12000), Chips: []string{"data exported"}}, nil
}

func (a *Agent) toolRestoreBackup(ctx context.Context, _ ToolContext, input json.RawMessage) (ToolResult, error) {
	var in struct {
		ArchiveBase64 string `json:"archive_base64"`
	}
	if err := json.Unmarshal(input, &in); err != nil || strings.TrimSpace(in.ArchiveBase64) == "" {
		return ToolResult{}, fmt.Errorf("archive_base64 required")
	}
	data, err := base64.StdEncoding.DecodeString(strings.TrimSpace(in.ArchiveBase64))
	if err != nil {
		return ToolResult{}, fmt.Errorf("invalid base64 archive: %w", err)
	}
	if len(data) == 0 {
		return ToolResult{}, fmt.Errorf("empty archive")
	}
	res, err := a.Store.RestoreBackup(ctx, bytes.NewReader(data))
	if err != nil {
		return ToolResult{}, err
	}
	a.Store.AddEvent(ctx, "backup", fmt.Sprintf("backup restored · %d projects", res.Projects), false)
	raw, _ := json.Marshal(map[string]any{"ok": true, "projects": res.Projects, "pre_import_backup": res.PreImportBackup})
	return ToolResult{Content: string(raw), Chips: []string{"backup restored"}}, nil
}
