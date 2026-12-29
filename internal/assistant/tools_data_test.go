package assistant

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/oc-products/barney/internal/browser"
	"github.com/oc-products/barney/internal/dataforseo"
	"github.com/oc-products/barney/internal/enrich"
	"github.com/oc-products/barney/internal/store"
)

type benchBrowser struct{ html string }

func (b benchBrowser) Render(_ context.Context, raw string, _ browser.Options) (browser.Page, error) {
	return browser.Page{URL: raw, HTML: b.html, Title: "Acme AI"}, nil
}
func (benchBrowser) Available() bool { return true }
func (benchBrowser) Name() string    { return "bench" }

type benchRanks struct{}

func (benchRanks) Available() bool { return true }
func (benchRanks) OrganicSERP(context.Context, string, string, string) ([]dataforseo.SerpResult, error) {
	return []dataforseo.SerpResult{{Title: "Acme", URL: "https://acme.ai", Rank: 1}}, nil
}
func (benchRanks) RankedKeywords(context.Context, string, int) ([]dataforseo.RankedKeyword, error) {
	return []dataforseo.RankedKeyword{{Keyword: "ai support", Rank: 1, Volume: 120, Position: 2}}, nil
}

type benchPeople struct{}

func (benchPeople) Available() bool { return true }
func (benchPeople) DomainSearch(context.Context, []string, int) ([]enrich.Person, error) {
	return nil, nil
}
func (benchPeople) Validate(context.Context, string) (enrich.Validation, error) {
	return enrich.Validation{Result: "valid", Status: "deliverable", Confidence: 0.95}, nil
}
func (benchPeople) ReverseLookup(context.Context, string) (enrich.Person, error) {
	return enrich.Person{}, nil
}
func (benchPeople) Balance(context.Context) (float64, error) { return 10, nil }

type benchEnricher struct{}

func (benchEnricher) EnrichCompany(context.Context, string) (int, int, error) { return 2, 1, nil }

func TestAdminAndDataSourceToolsExecute(t *testing.T) {
	ctx := context.Background()
	a, st := testAssistant(t, nil)
	a.Svc.Browser = benchBrowser{html: `<html><head><title>Acme AI</title><meta name="description" content="AI support automation for SaaS teams"></head><body>Built with Lovable and Supabase</body></html>`}
	a.Ranks = benchRanks{}
	a.People = benchPeople{}
	a.Enricher = benchEnricher{}

	res, err := a.toolAnalyseSite(ctx, ToolContext{}, json.RawMessage(`{"domain":"https://acme.ai:443/about"}`))
	if err != nil || !strings.Contains(res.Content, "Acme AI") {
		t.Fatalf("analyse_site: %v %q", err, res.Content)
	}
	res, err = a.toolImportCompanies(ctx, ToolContext{}, json.RawMessage(`{"text":"northwind.co.uk\nnot a domain"}`))
	if err != nil || !strings.Contains(res.Content, `"imported":1`) {
		t.Fatalf("import_companies: %v %q", err, res.Content)
	}
	north, err := st.CompanyByDomain(ctx, "northwind.co.uk")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.AddObservation(ctx, north.ID, "TECH_STACK", "React", "homepage markers", 0.9); err != nil {
		t.Fatal(err)
	}
	res, err = a.toolGetCompany(ctx, ToolContext{}, json.RawMessage(`{"domain":"northwind.co.uk"}`))
	if err != nil || !strings.Contains(res.Content, "TECH_STACK") || !strings.Contains(res.Content, "React") {
		t.Fatalf("get_company: %v %q", err, res.Content)
	}
	res, err = a.toolListCompanies(ctx, ToolContext{}, nil)
	if err != nil || !strings.Contains(res.Content, "React") {
		t.Fatalf("list_companies: %v %q", err, res.Content)
	}
	res, err = a.toolDiscoverCompanies(ctx, ToolContext{}, nil)
	if err != nil || !strings.Contains(res.Content, "job_id") {
		t.Fatalf("discover_companies: %v %q", err, res.Content)
	}
	if res, err = a.toolDiscoverCompanies(ctx, ToolContext{}, nil); err != nil || !strings.Contains(res.Content, "already queued") {
		t.Fatalf("discover duplicate: %v %q", err, res.Content)
	}
	res, err = a.toolEnrichCompany(ctx, ToolContext{}, json.RawMessage(`{"domain":"northwind.co.uk"}`))
	if err != nil || !strings.Contains(res.Content, `"found":2`) {
		t.Fatalf("enrich_company: %v %q", err, res.Content)
	}
	res, err = a.toolRankedKeywords(ctx, ToolContext{}, json.RawMessage(`{"domain":"acme.ai","limit":5}`))
	if err != nil || !strings.Contains(res.Content, "ai support") {
		t.Fatalf("ranked_keywords: %v %q", err, res.Content)
	}
	res, err = a.toolVerifyEmail(ctx, ToolContext{}, json.RawMessage(`{"email":"ada@acme.ai"}`))
	if err != nil || !strings.Contains(res.Content, `"email_status":"verified"`) {
		t.Fatalf("verify_email: %v %q", err, res.Content)
	}
	res, err = a.toolApplySetup(ctx, ToolContext{}, json.RawMessage(`{"domain":"acme.ai","icp":{"industries":["SaaS"],"titles":["CTO"],"exclude":["agencies"]},"offers":[{"name":"Capacity","angle":"A senior pod.","signal":"HIRING_ROLE — role open","proof":"Two builds.","cta":"Call","on":true}],"product_text":"capacity pods"}`))
	if err != nil || !strings.Contains(res.Content, "Setup applied") {
		t.Fatalf("apply_setup: %v %q", err, res.Content)
	}
	_, offers, _, _, product, _ := st.Settings(ctx)
	if len(offers) != 1 || product != "capacity pods" {
		t.Fatalf("apply_setup did not persist: offers=%+v product=%q", offers, product)
	}
	res, err = a.toolExportData(ctx, ToolContext{}, nil)
	if err != nil || !strings.Contains(res.Content, "type,company") {
		t.Fatalf("export_data: %v %q", err, res.Content)
	}
	res, err = a.toolCreateBackup(ctx, ToolContext{}, nil)
	if err != nil || !strings.Contains(res.Content, `"ok":true`) {
		t.Fatalf("create_backup: %v %q", err, res.Content)
	}
	res, err = a.toolExportBackup(ctx, ToolContext{}, nil)
	if err != nil {
		t.Fatalf("export_backup: %v %q", err, res.Content)
	}
	var exported struct{ Path string }
	_ = json.Unmarshal([]byte(res.Content), &exported)
	if exported.Path == "" {
		t.Fatalf("export_backup path missing: %q", res.Content)
	}
	if _, err := os.Stat(exported.Path); err != nil {
		t.Fatalf("exported archive missing: %v", err)
	}
	_ = os.Remove(exported.Path)

	before, err := st.ActiveProject(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.NewProject(ctx, "Second", "second.example"); err != nil {
		t.Fatal(err)
	}
	res, err = a.toolListProjects(ctx, ToolContext{}, nil)
	if err != nil || !strings.Contains(res.Content, "Second") {
		t.Fatalf("list_projects: %v %q", err, res.Content)
	}
	res, err = a.toolSwitchProject(ctx, ToolContext{}, json.RawMessage(`{"project_id":"`+before.ID+`"}`))
	if err != nil || !strings.Contains(res.Content, before.ID) {
		t.Fatalf("switch_project: %v %q", err, res.Content)
	}
	if now, _ := st.ActiveProject(ctx); now.ID != before.ID {
		t.Fatalf("active project not restored: %+v", now)
	}
	res, err = a.toolSuppressContact(ctx, ToolContext{}, json.RawMessage(`{"value":"blocked@example.com","reason":"asked"}`))
	if err != nil || !strings.Contains(res.Content, "suppressed") {
		t.Fatalf("suppress_contact: %v %q", err, res.Content)
	}
	res, err = a.toolListSuppressions(ctx, ToolContext{}, nil)
	if err != nil || !strings.Contains(res.Content, "blocked@example.com") {
		t.Fatalf("list_suppressions: %v %q", err, res.Content)
	}
	res, err = a.toolListEvents(ctx, ToolContext{}, json.RawMessage(`{"limit":50}`))
	if err != nil || !strings.Contains(res.Content, "suppress") {
		t.Fatalf("list_events: %v %q", err, res.Content)
	}
	res, err = a.toolSetPaused(ctx, ToolContext{}, json.RawMessage(`{"paused":true,"reason":"break"}`))
	if err != nil || !strings.Contains(res.Content, "paused") {
		t.Fatalf("set_paused: %v %q", err, res.Content)
	}
	var sending store.Sending
	_, _, _, sending, _, _ = st.Settings(ctx)
	if !sending.Paused {
		t.Fatal("set_paused did not persist")
	}
}
