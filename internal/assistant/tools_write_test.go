package assistant

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/oc-products/barney/internal/store"
)

func TestSetOffersValidatesBeforeSaving(t *testing.T) {
	ctx := context.Background()
	a, st := testAssistant(t, nil)
	bad := `{"offers":[{"name":"Too many words in this offer name","angle":"A.","signal":"HIRING_ROLE — role open","proof":"proof","cta":"call"}]}`
	if _, err := a.toolSetOffers(ctx, ToolContext{MessageID: "m1"}, json.RawMessage(bad)); err == nil {
		t.Fatal("offer name over six words must be rejected")
	}
	if _, err := a.toolSetOffers(ctx, ToolContext{MessageID: "m1"}, json.RawMessage(`{"offers":[{"name":"Capacity","angle":"One sentence.","signal":"NOT_A_CODE — detail","proof":"proof","cta":"call"}]}`)); err == nil {
		t.Fatal("unknown signal code must be rejected")
	}
	good := `{"offers":[{"name":"Capacity","angle":"One sentence.","signal":"HIRING_ROLE — role open","proof":"proof","cta":"call"}]}`
	if _, err := a.toolSetOffers(ctx, ToolContext{MessageID: "m2"}, json.RawMessage(good)); err != nil {
		t.Fatal(err)
	}
	_, offers, _, _, _, _ := st.Settings(ctx)
	if len(offers) != 1 || offers[0].ID != "of1" || offers[0].Signal != "HIRING_ROLE — role open" || !offers[0].On {
		t.Fatalf("offers not normalized/saved: %+v", offers)
	}
	off := `{"offers":[{"name":"Paused","angle":"B.","signal":"TECH_STACK — stack","proof":"proof","cta":"call","on":false}]}`
	if _, err := a.toolSetOffers(ctx, ToolContext{MessageID: "m3"}, json.RawMessage(off)); err != nil {
		t.Fatal(err)
	}
	_, offers, _, _, _, _ = st.Settings(ctx)
	if len(offers) != 1 || offers[0].On {
		t.Fatalf("explicit on:false not preserved: %+v", offers)
	}
}

func TestDraftSequenceUsesOfferSignalAndCompanyContext(t *testing.T) {
	ctx := context.Background()
	a, st := testAssistant(t, nil)
	if _, err := a.toolSetOffers(ctx, ToolContext{MessageID: "m1"}, json.RawMessage(`{"offers":[{"name":"Capacity","angle":"A senior pod ships features.","signal":"TECH_STACK — Lovable + Supabase stack","proof":"Two builds shipped.","cta":"30-minute call","on":true}]}`)); err != nil {
		t.Fatal(err)
	}
	if err := st.SetSetting(ctx, "product", "fixed-scope review of AI-built apps"); err != nil {
		t.Fatal(err)
	}
	co, _, err := st.UpsertCompany(ctx, "acme.ai", "Acme AI", "profiled")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.AddObservation(ctx, co.ID, "HIRING_ROLE", "warehouse role open 60 days", "careers page", 0.9); err != nil {
		t.Fatal(err)
	}
	res, err := a.toolDraftSequence(ctx, ToolContext{}, json.RawMessage(`{"offer":"Capacity","company_id":"`+co.ID+`"}`))
	if err != nil {
		t.Fatal(err)
	}
	text := strings.ToLower(res.Content)
	if !strings.Contains(text, "warehouse role") {
		t.Fatalf("draft did not pick the company's best signal: %s", res.Content)
	}
	if !strings.Contains(text, "acme ai") || !strings.Contains(text, "fixed-scope review") {
		t.Fatalf("draft is missing company/product context: %s", res.Content)
	}
	var steps []store.TemplateStep
	if err := json.Unmarshal([]byte(res.Content), &steps); err != nil || len(steps) != 3 {
		t.Fatalf("draft is not a 3-step JSON array: err=%v content=%s", err, res.Content)
	}
}
