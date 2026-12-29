package assistant

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/oc-products/barney/internal/agent"
	"github.com/oc-products/barney/internal/domain"
	"github.com/oc-products/barney/internal/service"
	"github.com/oc-products/barney/internal/store"
)

// registerWriteTools adds tools that change settings or templates. Every one
// snapshots the previous value so the UI can offer Undo. None of them can send
// mail or read a password.
func (a *Agent) registerWriteTools() {
	a.Tools = append(a.Tools,
		Tool{
			Name:        "set_icp",
			Description: "Replace the ideal-customer profile. Use when the operator asks to change industries, size, titles, geography, triggers or exclusions.",
			Schema: object(map[string]any{
				"industries": map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
				"size":       map[string]any{"type": "string"},
				"titles":     map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
				"geo":        map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
				"triggers":   map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
				"exclude":    map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
			}),
			Run: a.toolSetICP,
		},
		Tool{
			Name:        "set_product",
			Description: "Replace the product line (what the operator sells). Makes outreach specific instead of echoing signals.",
			Schema: object(map[string]any{
				"text": map[string]any{"type": "string", "description": "One-line description of the product/service sold"},
			}, "text"),
			Run: a.toolSetProduct,
		},
		Tool{
			Name:        "update_project",
			Description: "Update a project's display name and/or description; defaults to the active project.",
			Schema: object(map[string]any{
				"project_id":  map[string]any{"type": "string", "description": "optional project id, defaults to active project"},
				"name":        map[string]any{"type": "string"},
				"description": map[string]any{"type": "string"},
			}),
			Run: a.toolUpdateProject,
		},
		Tool{
			Name:        "set_offers",
			Description: "Replace the offer list. Each offer needs name, angle, signal, proof and cta; offers default to on unless 'on': false is set.",
			Schema: object(map[string]any{
				"offers": arraySchema(map[string]any{
					"id":     map[string]any{"type": "string"},
					"name":   map[string]any{"type": "string"},
					"on":     map[string]any{"type": "boolean"},
					"angle":  map[string]any{"type": "string"},
					"signal": map[string]any{"type": "string"},
					"proof":  map[string]any{"type": "string"},
					"cta":    map[string]any{"type": "string"},
				}),
			}, "offers"),
			Run: a.toolSetOffers,
		},
		Tool{
			Name:        "create_sequence",
			Description: "Create a sequence template for an offer. Three steps is the norm; subjects and bodies are plain text.",
			Schema: object(map[string]any{
				"name":  map[string]any{"type": "string"},
				"offer": map[string]any{"type": "string"},
				"steps": arraySchema(map[string]any{
					"subject": map[string]any{"type": "string"},
					"body":    map[string]any{"type": "string"},
					"delay":   map[string]any{"type": "string"},
				}),
			}, "name", "steps"),
			Run: a.toolCreateSequence,
		},
		Tool{
			Name:        "update_sequence",
			Description: "Rewrite a sequence's name, steps or running state.",
			Schema: object(map[string]any{
				"id":   map[string]any{"type": "string"},
				"name": map[string]any{"type": "string"},
				"on":   map[string]any{"type": "boolean"},
				"steps": arraySchema(map[string]any{
					"subject": map[string]any{"type": "string"},
					"body":    map[string]any{"type": "string"},
					"delay":   map[string]any{"type": "string"},
				}),
			}, "id"),
			Run: a.toolUpdateSequence,
		},
		Tool{
			Name:        "draft_sequence",
			Description: "Ask the writer for a three-step sequence for an offer, optionally grounded in a company and prospect, and return it as text. Writes nothing.",
			Schema: object(map[string]any{
				"offer":       map[string]any{"type": "string", "description": "offer id or name"},
				"signal":      map[string]any{"type": "string", "description": "signal code or 'CODE — detail'; defaults to the offer's signal"},
				"company_id":  map[string]any{"type": "string", "description": "optional company id for grounded copy"},
				"domain":      map[string]any{"type": "string", "description": "optional company domain instead of company_id"},
				"prospect_id": map[string]any{"type": "string", "description": "optional prospect id for grounded copy"},
			}, "offer"),
			ReadOnly: true,
			Run:      a.toolDraftSequence,
		},
		Tool{
			Name:        "set_sending",
			Description: "Update sending guardrails. Approval stays on regardless of input.",
			Schema: object(map[string]any{
				"daily_sends":         map[string]any{"type": "integer"},
				"per_company_per_day": map[string]any{"type": "integer"},
				"max_credits":         map[string]any{"type": "integer"},
				"bounce_kill":         map[string]any{"type": "number"},
				"quiet_start":         map[string]any{"type": "string"},
				"quiet_end":           map[string]any{"type": "string"},
				"timezone":            map[string]any{"type": "string"},
				"postal_address":      map[string]any{"type": "string"},
				"optout":              map[string]any{"type": "string"},
				"catch_all":           map[string]any{"type": "boolean"},
				"stop_on_reply":       map[string]any{"type": "boolean"},
				"send_window":         map[string]any{"type": "string"},
			}),
			Run: a.toolSetSending,
		},
		Tool{
			Name:        "enroll",
			Description: "Write cold-email drafts for the verified prospects of the given companies. Drafts still need per-email approval.",
			Schema: object(map[string]any{
				"template_id": map[string]any{"type": "string"},
				"company_ids": map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
			}, "template_id", "company_ids"),
			Run: a.toolEnroll,
		},
		Tool{
			Name:        "delete_templates",
			Description: "Permanently remove sequence templates and their campaigns/drafts. Destructive: use only when the operator explicitly asks to delete or clear templates.",
			Schema: object(map[string]any{
				"template_ids": map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
				"names":        map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
			}),
			Run: a.toolDeleteTemplates,
		},
		Tool{
			Name:        "delete_companies",
			Description: "Permanently remove companies and their prospects, drafts, conversations and signals. Destructive: use only when the operator explicitly asks to delete or clear these leads/companies.",
			Schema: object(map[string]any{
				"company_ids": map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
				"domains":     map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
			}),
			Run: a.toolDeleteCompanies,
		},
		Tool{
			Name:        "set_signal",
			Description: "Confirm or unconfirm a signal code.",
			Schema: object(map[string]any{
				"code":   map[string]any{"type": "string"},
				"status": map[string]any{"type": "string", "enum": []string{"confirmed", "proposed"}},
			}, "code", "status"),
			Run: a.toolSetSignal,
		},
		Tool{
			Name:        "open_mailbox_form",
			Description: "Open the mailbox form in the UI, optionally prefilled with email and SMTP host. The operator types the password; you never see it.",
			Schema: object(map[string]any{
				"email":    map[string]any{"type": "string"},
				"provider": map[string]any{"type": "string", "enum": []string{"gmail", "m365", "smtp"}},
				"host":     map[string]any{"type": "string"},
				"port":     map[string]any{"type": "integer"},
			}),
			ReadOnly: true,
			Run:      a.toolOpenMailboxForm,
		},
	)
}

func (a *Agent) toolSetICP(ctx context.Context, tc ToolContext, input json.RawMessage) (ToolResult, error) {
	var icp store.ICP
	if err := json.Unmarshal(input, &icp); err != nil {
		return ToolResult{}, fmt.Errorf("invalid icp: %w", err)
	}
	before, _ := a.Store.SettingsRaw(ctx, "icp")
	old := store.ICP{}
	_ = json.Unmarshal([]byte(before), &old)

	undoID, err := a.Store.RecordUndo(ctx, tc.MessageID, "icp", "icp", old)
	if err != nil {
		return ToolResult{}, err
	}
	if err := a.Svc.SetICP(ctx, icp); err != nil {
		return ToolResult{}, err
	}
	changed := diffLists("industries", old.Industries, icp.Industries)
	changed = append(changed, diffLists("titles", old.Titles, icp.Titles)...)
	changed = append(changed, diffLists("geo", old.Geo, icp.Geo)...)
	changed = append(changed, diffLists("triggers", old.Triggers, icp.Triggers)...)
	changed = append(changed, diffLists("exclude", old.Exclude, icp.Exclude)...)
	if old.Size != icp.Size {
		changed = append(changed, fmt.Sprintf("size %q → %q", old.Size, icp.Size))
	}
	return ToolResult{
		Content: fmt.Sprintf("ICP saved. Changes: %s", strings.Join(orNone(changed), "; ")),
		Chips:   []string{"ICP updated"},
		UndoID:  undoID,
		Changed: changed,
	}, nil
}

func (a *Agent) toolSetProduct(ctx context.Context, tc ToolContext, input json.RawMessage) (ToolResult, error) {
	var in struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal(input, &in); err != nil {
		return ToolResult{}, fmt.Errorf("invalid product: %w", err)
	}
	text := strings.TrimSpace(in.Text)
	if text == "" {
		return ToolResult{}, fmt.Errorf("product text required")
	}
	old := ""
	if raw, err := a.Store.SettingsRaw(ctx, "product"); err == nil && raw != "" {
		_ = json.Unmarshal([]byte(raw), &old)
	}
	undoID, err := a.Store.RecordUndo(ctx, tc.MessageID, "product", "product", old)
	if err != nil {
		return ToolResult{}, err
	}
	if err := a.Svc.SetProduct(ctx, text); err != nil {
		return ToolResult{}, err
	}
	return ToolResult{
		Content: "Product line updated: " + text,
		Chips:   []string{"product updated"},
		UndoID:  undoID,
		Changed: []string{fmt.Sprintf("product %q → %q", old, text)},
	}, nil
}

func (a *Agent) toolUpdateProject(ctx context.Context, tc ToolContext, input json.RawMessage) (ToolResult, error) {
	var in struct {
		ProjectID   string  `json:"project_id"`
		Name        *string `json:"name"`
		Description *string `json:"description"`
	}
	if err := json.Unmarshal(input, &in); err != nil {
		return ToolResult{}, fmt.Errorf("invalid project: %w", err)
	}
	if in.Name == nil && in.Description == nil {
		return ToolResult{}, fmt.Errorf("name or description required")
	}
	project, err := a.Store.ActiveProject(ctx)
	if strings.TrimSpace(in.ProjectID) != "" {
		id := strings.TrimSpace(in.ProjectID)
		projects, listErr := a.Store.ListProjects(ctx)
		if listErr != nil {
			return ToolResult{}, listErr
		}
		found := false
		for _, p := range projects {
			if p.ID == id {
				project, found = p, true
				break
			}
		}
		if found {
			err = nil
		} else {
			err = fmt.Errorf("project not found")
		}
	}
	if err != nil {
		return ToolResult{}, err
	}
	name, description := project.Name, project.Description
	if in.Name != nil {
		name = strings.TrimSpace(*in.Name)
		if name == "" {
			return ToolResult{}, fmt.Errorf("project name cannot be empty")
		}
	}
	if in.Description != nil {
		description = strings.TrimSpace(*in.Description)
	}
	undoID, err := a.Store.RecordUndo(ctx, tc.MessageID, "project", project.ID, project)
	if err != nil {
		return ToolResult{}, err
	}
	if _, err := a.Store.UpdateProject(ctx, project.ID, name, description); err != nil {
		return ToolResult{}, err
	}
	changed := []string{}
	if name != project.Name {
		changed = append(changed, fmt.Sprintf("name %q → %q", project.Name, name))
	}
	if description != project.Description {
		changed = append(changed, fmt.Sprintf("description updated (%d chars)", len(description)))
	}
	return ToolResult{
		Content: "Project updated. Changes: " + strings.Join(orNone(changed), "; "),
		Chips:   []string{"project updated"},
		UndoID:  undoID,
		Changed: changed,
	}, nil
}

func (a *Agent) toolSetOffers(ctx context.Context, tc ToolContext, input json.RawMessage) (ToolResult, error) {
	var in struct {
		Offers []offerInput `json:"offers"`
	}
	if err := json.Unmarshal(input, &in); err != nil {
		return ToolResult{}, fmt.Errorf("invalid offers: %w", err)
	}
	offers, err := normalizeOffers(offerInputsToOffers(in.Offers))
	if err != nil {
		return ToolResult{}, err
	}
	before, _ := a.Store.SettingsRaw(ctx, "offers")
	undoID, err := a.Store.RecordUndo(ctx, tc.MessageID, "offers", "offers", json.RawMessage(before))
	if err != nil {
		return ToolResult{}, err
	}
	if err := a.Svc.SetOffers(ctx, offers); err != nil {
		return ToolResult{}, err
	}
	names := make([]string, 0, len(offers))
	for _, o := range offers {
		names = append(names, o.Name)
	}
	return ToolResult{
		Content: fmt.Sprintf("Saved %d offers: %s", len(offers), strings.Join(names, ", ")),
		Chips:   []string{fmt.Sprintf("%d offers", len(offers))},
		UndoID:  undoID,
	}, nil
}

type offerInput struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	On     *bool  `json:"on"`
	Angle  string `json:"angle"`
	Signal string `json:"signal"`
	Proof  string `json:"proof"`
	CTA    string `json:"cta"`
}

func offerInputsToOffers(in []offerInput) []store.Offer {
	out := make([]store.Offer, 0, len(in))
	for _, o := range in {
		on := true
		if o.On != nil {
			on = *o.On
		}
		out = append(out, store.Offer{
			ID: o.ID, Name: o.Name, On: on, Angle: o.Angle,
			Signal: o.Signal, Proof: o.Proof, CTA: o.CTA,
		})
	}
	return out
}

func normalizeOffers(offers []store.Offer) ([]store.Offer, error) {
	if len(offers) == 0 {
		return nil, fmt.Errorf("at least one offer is required")
	}
	validCodes := map[string]bool{}
	for _, code := range service.SignalCodes {
		validCodes[strings.ToUpper(code)] = true
	}
	seenNames := map[string]bool{}
	seenSignals := map[string]bool{}
	out := make([]store.Offer, 0, len(offers))
	for i, o := range offers {
		o.ID = strings.TrimSpace(o.ID)
		o.Name = strings.TrimSpace(o.Name)
		o.Angle = strings.TrimSpace(o.Angle)
		o.Signal = strings.TrimSpace(o.Signal)
		o.Proof = strings.TrimSpace(o.Proof)
		o.CTA = strings.TrimSpace(o.CTA)
		required := []struct{ name, value string }{
			{"name", o.Name}, {"angle", o.Angle}, {"signal", o.Signal},
			{"proof", o.Proof}, {"cta", o.CTA},
		}
		for _, field := range required {
			if field.value == "" {
				return nil, fmt.Errorf("offer %d: %s is required", i+1, field.name)
			}
		}
		if len(strings.Fields(o.Name)) > 6 {
			return nil, fmt.Errorf("offer %d: name must be 6 words or fewer", i+1)
		}
		if len(o.Angle) > 220 {
			return nil, fmt.Errorf("offer %d: angle must be one short sentence (max 220 chars)", i+1)
		}
		code, detail, _ := strings.Cut(o.Signal, "—")
		code = strings.ToUpper(strings.TrimSpace(code))
		detail = strings.TrimSpace(detail)
		if !validCodes[code] {
			return nil, fmt.Errorf("offer %d: signal must start with a valid signal code (%s)", i+1, strings.Join(service.SignalCodes, ", "))
		}
		if detail == "" {
			return nil, fmt.Errorf("offer %d: signal needs a specific detail after the code (CODE — detail)", i+1)
		}
		o.Signal = code + " — " + detail
		if seenNames[strings.ToLower(o.Name)] {
			return nil, fmt.Errorf("offer %d: duplicate name %q", i+1, o.Name)
		}
		seenNames[strings.ToLower(o.Name)] = true
		if seenSignals[strings.ToLower(o.Signal)] {
			return nil, fmt.Errorf("offer %d: duplicate signal %q", i+1, o.Signal)
		}
		seenSignals[strings.ToLower(o.Signal)] = true
		if o.ID == "" {
			o.ID = fmt.Sprintf("of%d", i+1)
		}
		out = append(out, o)
	}
	return out, nil
}

func (a *Agent) toolCreateSequence(ctx context.Context, tc ToolContext, input json.RawMessage) (ToolResult, error) {
	var in struct {
		Name  string               `json:"name"`
		Offer string               `json:"offer"`
		Steps []store.TemplateStep `json:"steps"`
	}
	if err := json.Unmarshal(input, &in); err != nil {
		return ToolResult{}, fmt.Errorf("invalid sequence: %w", err)
	}
	id, err := a.Svc.CreateTemplate(ctx, in.Name, in.Offer, in.Steps)
	if err != nil {
		return ToolResult{}, err
	}
	return ToolResult{
		Content: fmt.Sprintf("Created sequence %s (%s) with %d steps.", in.Name, id, len(in.Steps)),
		Chips:   []string{"sequence created"},
		Extra:   map[string]any{"template_id": id},
	}, nil
}

func (a *Agent) toolUpdateSequence(ctx context.Context, tc ToolContext, input json.RawMessage) (ToolResult, error) {
	var in struct {
		ID    string               `json:"id"`
		Name  *string              `json:"name"`
		On    *bool                `json:"on"`
		Steps []store.TemplateStep `json:"steps"`
	}
	if err := json.Unmarshal(input, &in); err != nil {
		return ToolResult{}, fmt.Errorf("invalid sequence: %w", err)
	}
	if in.ID == "" {
		return ToolResult{}, fmt.Errorf("id required")
	}
	tpl, err := a.Store.GetTemplate(ctx, in.ID)
	if err != nil {
		return ToolResult{}, fmt.Errorf("template not found")
	}
	undoID, _ := a.Store.RecordUndo(ctx, tc.MessageID, "template", in.ID, tpl)
	var offer *string
	if err := a.Svc.UpdateTemplate(ctx, in.ID, in.Name, offer, in.On, in.Steps); err != nil {
		return ToolResult{}, err
	}
	return ToolResult{Content: "Sequence updated.", Chips: []string{"sequence updated"}, UndoID: undoID}, nil
}

func (a *Agent) toolDraftSequence(ctx context.Context, _ ToolContext, input json.RawMessage) (ToolResult, error) {
	var in struct {
		Offer      string `json:"offer"`
		Signal     string `json:"signal"`
		CompanyID  string `json:"company_id"`
		Domain     string `json:"domain"`
		ProspectID string `json:"prospect_id"`
	}
	if err := json.Unmarshal(input, &in); err != nil {
		return ToolResult{}, err
	}
	_, offers, _, _, _, _ := a.Store.Settings(ctx)
	var offer store.Offer
	for _, o := range offers {
		if o.ID == in.Offer || strings.EqualFold(o.Name, in.Offer) {
			offer = o
			break
		}
	}
	if offer.ID == "" && len(offers) > 0 {
		offer = offers[0]
	}
	if offer.ID == "" {
		return ToolResult{}, fmt.Errorf("no offers yet — create one first")
	}
	signal := service.SignalFromOffer(offer)
	var company store.Company
	if strings.TrimSpace(in.CompanyID) != "" {
		if c, err := a.Store.CompanyByID(ctx, strings.TrimSpace(in.CompanyID)); err == nil {
			company = c
		}
	} else if strings.TrimSpace(in.Domain) != "" {
		if d, ok := domain.NormalizeDomain(in.Domain); ok {
			if c, err := a.Store.CompanyByDomain(ctx, d); err == nil {
				company = c
			}
		}
	}
	if strings.TrimSpace(in.Signal) != "" {
		signal = observationFromString(in.Signal)
	} else if company.ID != "" {
		obs, _ := a.Store.Observations(ctx, company.ID)
		if best, ok := agent.BestSignal(obs, a.now()); ok {
			signal = best
		}
	}
	var prospect store.Prospect
	if strings.TrimSpace(in.ProspectID) != "" {
		if p, err := a.Store.ProspectByID(ctx, strings.TrimSpace(in.ProspectID)); err == nil {
			prospect = p
		}
	}
	steps := a.Svc.DraftStepsFor(ctx, agent.WriteInput{
		Company: company, Prospect: prospect, Offer: offer, Signal: signal,
	})
	raw, _ := json.Marshal(steps)
	return ToolResult{Content: string(raw), Chips: []string{"sequence drafted"}}, nil
}

func (a *Agent) now() time.Time {
	if a.Now != nil {
		return a.Now().UTC()
	}
	return time.Now().UTC()
}

func observationFromString(raw string) store.Observation {
	code, value, _ := strings.Cut(raw, "—")
	return store.Observation{Code: strings.ToUpper(strings.TrimSpace(code)), Value: strings.TrimSpace(value)}
}

func (a *Agent) toolSetSending(ctx context.Context, tc ToolContext, input json.RawMessage) (ToolResult, error) {
	var patch map[string]any
	if err := json.Unmarshal(input, &patch); err != nil {
		return ToolResult{}, fmt.Errorf("invalid sending rules: %w", err)
	}
	_, _, _, sending, _, _ := a.Store.Settings(ctx)
	before := sending
	if v, ok := patch["daily_sends"].(float64); ok {
		sending.DailySends = int(v)
	}
	if v, ok := patch["per_company_per_day"].(float64); ok {
		sending.PerCompanyDay = int(v)
	}
	if v, ok := patch["max_credits"].(float64); ok {
		sending.MaxCredits = int(v)
	}
	if v, ok := patch["bounce_kill"].(float64); ok {
		sending.BounceKill = v
	}
	if v, ok := patch["quiet_start"].(string); ok {
		sending.QuietStart = v
	}
	if v, ok := patch["quiet_end"].(string); ok {
		sending.QuietEnd = v
	}
	if v, ok := patch["timezone"].(string); ok {
		sending.Timezone = v
	}
	if v, ok := patch["postal_address"].(string); ok {
		sending.PostalAddress = v
	}
	if v, ok := patch["optout"].(string); ok {
		sending.OptOut = v
	}
	if v, ok := patch["catch_all"].(bool); ok {
		sending.CatchAll = v
	}
	if v, ok := patch["stop_on_reply"].(bool); ok {
		sending.StopOnReply = v
	}
	if v, ok := patch["send_window"].(string); ok {
		sending.SendWindow = v
	}
	undoID, _ := a.Store.RecordUndo(ctx, tc.MessageID, "sending", "sending", before)
	if err := a.Svc.SetSending(ctx, sending); err != nil {
		return ToolResult{}, err
	}
	return ToolResult{Content: "Sending rules updated; approval is still required for every send.", Chips: []string{"rules updated"}, UndoID: undoID}, nil
}

func (a *Agent) toolEnroll(ctx context.Context, _ ToolContext, input json.RawMessage) (ToolResult, error) {
	var in struct {
		TemplateID string   `json:"template_id"`
		CompanyIDs []string `json:"company_ids"`
	}
	if err := json.Unmarshal(input, &in); err != nil {
		return ToolResult{}, err
	}
	if len(in.CompanyIDs) == 0 {
		return ToolResult{}, fmt.Errorf("company_ids required")
	}
	result, err := a.Svc.Enroll(ctx, in.TemplateID, in.CompanyIDs)
	if err != nil {
		return ToolResult{}, err
	}
	return ToolResult{
		Content: fmt.Sprintf("Enrolled %d companies; %d drafts created for approval.", len(in.CompanyIDs), result.Drafts),
		Chips:   []string{fmt.Sprintf("%d drafts", result.Drafts)},
	}, nil
}

func (a *Agent) toolDeleteTemplates(ctx context.Context, _ ToolContext, input json.RawMessage) (ToolResult, error) {
	var in struct {
		TemplateIDs []string `json:"template_ids"`
		Names       []string `json:"names"`
	}
	if err := json.Unmarshal(input, &in); err != nil {
		return ToolResult{}, err
	}
	if len(in.TemplateIDs) == 0 && len(in.Names) == 0 {
		return ToolResult{}, fmt.Errorf("template_ids or names required")
	}
	seen := map[string]bool{}
	var targets []store.Template
	add := func(t store.Template) {
		if t.ID == "" || seen[t.ID] {
			return
		}
		seen[t.ID] = true
		targets = append(targets, t)
	}
	var missing []string
	for _, id := range in.TemplateIDs {
		t, err := a.Store.GetTemplate(ctx, strings.TrimSpace(id))
		if err != nil {
			missing = append(missing, id)
			continue
		}
		add(t)
	}
	if len(in.Names) > 0 {
		all, err := a.Store.ListTemplates(ctx)
		if err != nil {
			return ToolResult{}, err
		}
		for _, raw := range in.Names {
			name := strings.TrimSpace(raw)
			found := false
			for _, t := range all {
				if strings.EqualFold(strings.TrimSpace(t.Name), name) {
					add(t)
					found = true
				}
			}
			if !found {
				missing = append(missing, raw)
			}
		}
	}
	if len(targets) == 0 {
		return ToolResult{}, fmt.Errorf("no matching templates to delete")
	}
	deleted := make([]string, 0, len(targets))
	for _, t := range targets {
		if err := a.Store.DeleteTemplate(ctx, t.ID); err != nil {
			return ToolResult{}, fmt.Errorf("delete template %s: %w", t.Name, err)
		}
		deleted = append(deleted, fmt.Sprintf("%s (%s)", t.Name, t.ID))
	}
	content := fmt.Sprintf("Deleted %d templates: %s", len(deleted), strings.Join(deleted, ", "))
	if len(missing) > 0 {
		content += fmt.Sprintf(". Not found: %s", strings.Join(missing, ", "))
	}
	return ToolResult{
		Content: content,
		Chips:   []string{fmt.Sprintf("%d templates deleted", len(deleted))},
	}, nil
}

func (a *Agent) toolDeleteCompanies(ctx context.Context, _ ToolContext, input json.RawMessage) (ToolResult, error) {
	var in struct {
		CompanyIDs []string `json:"company_ids"`
		Domains    []string `json:"domains"`
	}
	if err := json.Unmarshal(input, &in); err != nil {
		return ToolResult{}, err
	}
	if len(in.CompanyIDs) == 0 && len(in.Domains) == 0 {
		return ToolResult{}, fmt.Errorf("company_ids or domains required")
	}
	seen := map[string]bool{}
	var targets []store.Company
	add := func(c store.Company) {
		if c.ID == "" || seen[c.ID] {
			return
		}
		seen[c.ID] = true
		targets = append(targets, c)
	}
	var missing []string
	for _, id := range in.CompanyIDs {
		c, err := a.Store.CompanyByID(ctx, strings.TrimSpace(id))
		if err != nil {
			missing = append(missing, id)
			continue
		}
		add(c)
	}
	for _, raw := range in.Domains {
		d, ok := domain.NormalizeDomain(raw)
		if !ok {
			missing = append(missing, raw)
			continue
		}
		c, err := a.Store.CompanyByDomain(ctx, d)
		if err != nil {
			missing = append(missing, raw)
			continue
		}
		add(c)
	}
	if len(targets) == 0 {
		return ToolResult{}, fmt.Errorf("no matching companies to delete")
	}
	deleted := make([]string, 0, len(targets))
	for _, c := range targets {
		if err := a.Store.DeleteCompany(ctx, c.ID); err != nil {
			return ToolResult{}, fmt.Errorf("delete %s: %w", c.Domain, err)
		}
		deleted = append(deleted, c.Domain)
	}
	content := fmt.Sprintf("Deleted %d companies: %s", len(deleted), strings.Join(deleted, ", "))
	if len(missing) > 0 {
		content += fmt.Sprintf(". Not found: %s", strings.Join(missing, ", "))
	}
	return ToolResult{
		Content: content,
		Chips:   []string{fmt.Sprintf("%d companies deleted", len(deleted))},
	}, nil
}

func (a *Agent) toolSetSignal(ctx context.Context, _ ToolContext, input json.RawMessage) (ToolResult, error) {
	var in struct {
		Code   string `json:"code"`
		Status string `json:"status"`
	}
	if err := json.Unmarshal(input, &in); err != nil {
		return ToolResult{}, err
	}
	if err := a.Svc.SetSignal(ctx, in.Code, in.Status); err != nil {
		return ToolResult{}, err
	}
	return ToolResult{Content: in.Code + " is now " + in.Status, Chips: []string{"signal " + in.Status}}, nil
}

func (a *Agent) toolOpenMailboxForm(_ context.Context, _ ToolContext, input json.RawMessage) (ToolResult, error) {
	var in struct {
		Email    string `json:"email"`
		Provider string `json:"provider"`
		Host     string `json:"host"`
		Port     int    `json:"port"`
	}
	_ = json.Unmarshal(input, &in)
	if in.Provider == "" {
		in.Provider = "gmail"
	}
	extra := map[string]any{
		"modal": "mailbox",
		"prefill": map[string]any{
			"email": in.Email, "provider": in.Provider, "host": in.Host, "port": in.Port,
		},
	}
	return ToolResult{
		Content: "Opened the mailbox form. Ask the operator to paste the app password or OAuth token there; you must not ask for it in chat.",
		Chips:   []string{"mailbox form"},
		Extra:   extra,
	}, nil
}

// ------------------------------------------------------------- helpers

func diffLists(label string, before, after []string) []string {
	added := minus(after, before)
	removed := minus(before, after)
	var out []string
	if len(added) > 0 {
		out = append(out, fmt.Sprintf("%s +%s", label, strings.Join(added, ", ")))
	}
	if len(removed) > 0 {
		out = append(out, fmt.Sprintf("%s -%s", label, strings.Join(removed, ", ")))
	}
	return out
}

func minus(a, b []string) []string {
	set := map[string]bool{}
	for _, v := range b {
		set[strings.ToLower(v)] = true
	}
	var out []string
	for _, v := range a {
		if !set[strings.ToLower(v)] {
			out = append(out, v)
		}
	}
	return out
}

func orNone(values []string) []string {
	if len(values) == 0 {
		return []string{"no field changed"}
	}
	return values
}
