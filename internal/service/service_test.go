package service

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/oc-products/barney/internal/store"
)

func testService(t *testing.T) (*Service, *store.Store) {
	t.Helper()
	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i + 3)
	}
	st, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "svc.db"), key, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return New(st, nil, slog.New(slog.NewTextHandler(io.Discard, nil))), st
}

func TestApplyICPRequiresIndustryAndCreatesTemplates(t *testing.T) {
	ctx := context.Background()
	svc, st := testService(t)

	if err := svc.ApplyICP(ctx, ApplyInput{Domain: "acme.com", ICP: store.ICP{}}); err == nil {
		t.Fatal("ICP without industries must be rejected")
	}

	offers := []store.Offer{
		{ID: "of1", Name: "Capacity", On: true, Signal: "HIRING_ROLE — role open"},
		{ID: "of2", Name: "Review", On: false, Signal: "TECH_STACK — ai built"},
	}
	err := svc.ApplyICP(ctx, ApplyInput{
		Domain: "acme.com",
		ICP:    store.ICP{Industries: []string{"SaaS"}},
		Offers: offers,
	})
	if err != nil {
		t.Fatal(err)
	}
	icp, saved, setup, _, _, _ := st.Settings(ctx)
	if len(icp.Industries) != 1 || len(saved) != 2 {
		t.Fatalf("settings not applied: %+v %+v", icp, saved)
	}
	if setup.Step != 2 {
		t.Fatalf("setup step should advance to 2, got %d", setup.Step)
	}
	tpls, err := st.ListTemplates(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(tpls) != 1 {
		t.Fatalf("only the enabled offer should get a template, got %d", len(tpls))
	}
	if len(tpls[0].Steps) == 0 {
		t.Fatal("template should have fallback steps")
	}
}

func TestTemplateCreateUpdateAndStepsValidation(t *testing.T) {
	ctx := context.Background()
	svc, st := testService(t)

	if _, err := svc.CreateTemplate(ctx, "No steps", "of1", nil); err == nil {
		t.Fatal("empty steps must be rejected")
	}
	if _, err := svc.CreateTemplate(ctx, "Bad", "of1", []store.TemplateStep{{Subject: "", Body: "x"}}); err == nil {
		t.Fatal("missing subject must be rejected")
	}

	id, err := svc.CreateTemplate(ctx, "A · capacity", "of1", []store.TemplateStep{
		{Subject: "hello", Body: "body {{first_name}}"},
		{Subject: "again", Body: "second"},
	})
	if err != nil {
		t.Fatal(err)
	}
	tpl, err := st.GetTemplate(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if tpl.Steps[1].DelayHours != 72 || tpl.Steps[1].Delay != "Day 3" {
		t.Fatalf("default delay not applied: %+v", tpl.Steps[1])
	}

	name := "B · renamed"
	on := false
	err = svc.UpdateTemplate(ctx, id, &name, nil, &on, []store.TemplateStep{{Subject: "new", Body: "copy"}})
	if err != nil {
		t.Fatal(err)
	}
	updated, _ := st.GetTemplate(ctx, id)
	if updated.Name != name || len(updated.Steps) != 1 || updated.Steps[0].Subject != "new" {
		t.Fatalf("update not persisted: %+v", updated)
	}
	if on := updated.On; on {
		t.Fatal("On is derived from campaigns; helper should have paused it")
	}
}

func TestSetSendingForcesApproval(t *testing.T) {
	ctx := context.Background()
	svc, st := testService(t)
	in := store.Sending{DailySends: 10, PerCompanyDay: 2, MaxCredits: 50, BounceKill: 5, RequireApproval: false}
	if err := svc.SetSending(ctx, in); err != nil {
		t.Fatal(err)
	}
	_, _, _, saved, _, _ := st.Settings(ctx)
	if !saved.RequireApproval {
		t.Fatal("approval must stay on regardless of input")
	}
	if err := svc.SetSending(ctx, store.Sending{BounceKill: 200}); err == nil {
		t.Fatal("out-of-range bounce kill switch must be rejected")
	}
}

func TestSetSignalUnknownCode(t *testing.T) {
	ctx := context.Background()
	svc, _ := testService(t)
	if err := svc.SetSignal(ctx, "NOT_A_SIGNAL", "confirmed"); err == nil {
		t.Fatal("unknown signal must be rejected")
	}
	if err := svc.SetSignal(ctx, "TECH_STACK", "confirmed"); err != nil {
		t.Fatal(err)
	}
}
