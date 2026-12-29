package service

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/oc-products/barney/internal/agent"
	"github.com/oc-products/barney/internal/llm"
	"github.com/oc-products/barney/internal/store"
)

func testDraftService(t *testing.T, model llm.Client) *Service {
	t.Helper()
	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i + 7)
	}
	st, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "draft.db"), key, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return New(st, model, slog.New(slog.NewTextHandler(io.Discard, nil)))
}

func TestSetOffersReplacesDuplicateIDs(t *testing.T) {
	ctx := context.Background()
	svc := testDraftService(t, nil)
	offers := []store.Offer{
		{ID: "dup", Name: "One", Angle: "A.", Signal: "HIRING_ROLE — role", Proof: "P.", CTA: "Call", On: true},
		{ID: "dup", Name: "Two", Angle: "B.", Signal: "TECH_STACK — stack", Proof: "P.", CTA: "Call", On: true},
		{ID: "", Name: "Three", Angle: "C.", Signal: "NO_SCHEMA_MARKUP — missing", Proof: "P.", CTA: "Call", On: false},
	}
	if err := svc.SetOffers(ctx, offers); err != nil {
		t.Fatal(err)
	}
	_, saved, _, _, _, _ := svc.Store.Settings(ctx)
	seen := map[string]bool{}
	for _, o := range saved {
		if o.ID == "" || seen[o.ID] {
			t.Fatalf("duplicate or empty offer id saved: %+v", saved)
		}
		seen[o.ID] = true
	}
}

func TestCampaignStatusAndSnoozeValidateTargets(t *testing.T) {
	ctx := context.Background()
	svc := testDraftService(t, nil)
	if err := svc.SetCampaignStatus(ctx, "missing", "active"); err == nil {
		t.Fatal("unknown campaign must be rejected")
	}
	id, err := svc.CreateTemplate(ctx, "Seq", "of1", []store.TemplateStep{{Subject: "s", Body: "b"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.SetCampaignStatus(ctx, id, "paused"); err != nil {
		t.Fatalf("valid template id rejected: %v", err)
	}
	if err := svc.Snooze(ctx, "missing", 5); err == nil {
		t.Fatal("unknown conversation must be rejected")
	}
	co, _, err := svc.Store.UpsertCompany(ctx, "acme.com", "Acme", "profiled")
	if err != nil {
		t.Fatal(err)
	}
	p, _, err := svc.Store.UpsertProspect(ctx, store.Prospect{CompanyID: co.ID, Name: "Ada", Email: "ada@acme.com"})
	if err != nil {
		t.Fatal(err)
	}
	cid, err := svc.Store.UpsertConversation(ctx, p.ID, co.ID, "reply", "needs_you")
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.Snooze(ctx, cid, 5); err != nil {
		t.Fatal(err)
	}
	conv, _ := svc.Store.ConversationByID(ctx, cid)
	if conv.Status != "snoozed" || conv.SnoozedUntil == "" {
		t.Fatalf("conversation not snoozed: %+v", conv)
	}
}

func TestModelDraftMakesOfferIDsUnique(t *testing.T) {
	base := DraftSite{Domain: "acme.ai", Name: "Acme AI", ICP: store.ICP{Industries: []string{"SaaS"}, Titles: []string{"CTO"}, Exclude: []string{"agencies"}}}
	reply := `{"icp":{"industries":["SaaS"],"titles":["CTO"],"exclude":["agencies"]},"offers":[{"id":"of2","name":"One","angle":"A.","signal":"HIRING_ROLE — role open","proof":"P.","cta":"Call"},{"id":"of2","name":"Two","angle":"B.","signal":"TECH_STACK — stack","proof":"P.","cta":"Call"}],"product_text":"capacity"}`
	svc := testDraftService(t, &llm.Mock{Response: reply})
	got, ok := svc.modelDraft(context.Background(), base, agent.SiteFacts{Name: "Acme AI"})
	if !ok || len(got.Offers) != 2 {
		t.Fatalf("valid reply rejected: ok=%v offers=%+v", ok, got.Offers)
	}
	if got.Offers[0].ID == got.Offers[1].ID || got.Offers[0].ID == "" || got.Offers[1].ID == "" {
		t.Fatalf("duplicate/empty ids not fixed: %+v", got.Offers)
	}
}

func TestModelDraftRejectsInvalidOffersAndFallsBack(t *testing.T) {
	base := DraftSite{
		Domain: "acme.ai", Name: "Acme AI",
		ICP:     store.ICP{Industries: []string{"SaaS"}, Titles: []string{"CTO"}, Exclude: []string{"agencies"}},
		Offers:  []store.Offer{{ID: "of1", Name: "Capacity", Angle: "A.", Signal: "HIRING_ROLE — role", Proof: "P.", CTA: "Call"}},
		Product: "capacity",
	}
	badReplies := map[string]string{
		"bad signal":       `{"icp":{"industries":["SaaS"],"titles":["CTO"],"exclude":["agencies"]},"offers":[{"name":"Capacity","angle":"A.","signal":"NO_SUCH_CODE — detail","proof":"P.","cta":"Call"}]}`,
		"duplicate":        `{"icp":{"industries":["SaaS"],"titles":["CTO"],"exclude":["agencies"]},"offers":[{"name":"Capacity","angle":"A.","signal":"HIRING_ROLE — one","proof":"P.","cta":"Call"},{"name":"capacity","angle":"B.","signal":"TECH_STACK — two","proof":"P.","cta":"Call"}]}`,
		"duplicate signal": `{"icp":{"industries":["SaaS"],"titles":["CTO"],"exclude":["agencies"]},"offers":[{"name":"One","angle":"A.","signal":"HIRING_ROLE — role open","proof":"P.","cta":"Call"},{"name":"Two","angle":"B.","signal":"HIRING_ROLE — role open","proof":"P.","cta":"Call"}]}`,
	}
	for name, reply := range badReplies {
		svc := testDraftService(t, &llm.Mock{Response: reply})
		got, ok := svc.modelDraft(context.Background(), base, agent.SiteFacts{Name: "Acme AI", Description: "AI support automation", Tech: []string{"Lovable"}})
		if ok || got.Offers[0].Name != base.Offers[0].Name {
			t.Fatalf("%s: expected deterministic fallback, ok=%v offers=%+v", name, ok, got.Offers)
		}
	}
	good := `{"icp":{"industries":["SaaS"],"titles":["CTO"],"exclude":["agencies"]},"offers":[{"name":"Capacity","angle":"A.","signal":"HIRING_ROLE — role open","proof":"P.","cta":"Call"}],"product_text":"capacity"}`
	svc := testDraftService(t, &llm.Mock{Response: good})
	got, ok := svc.modelDraft(context.Background(), base, agent.SiteFacts{Name: "Acme AI"})
	if !ok || len(got.Offers) != 1 || got.Offers[0].ID != "of1" || got.Offers[0].Signal != "HIRING_ROLE — role open" {
		t.Fatalf("valid model reply rejected: ok=%v offers=%+v", ok, got.Offers)
	}
}
