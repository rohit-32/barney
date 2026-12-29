package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/oc-products/barney/internal/auth"
	"github.com/oc-products/barney/internal/store"
)

func testServer(t *testing.T) (*Server, http.Handler, string) {
	t.Helper()
	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i + 7)
	}
	st, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "api.db"), key, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	mgr := auth.New("admin", "secret-pass", strings.Repeat("k", 32), st)
	signed, err := mgr.Login(context.Background(), "admin", "secret-pass", "test")
	if err != nil {
		t.Fatal(err)
	}
	e, srv := New(log, st, nil, nil, nil, nil, nil, mgr, nil)
	return srv, e, signed.AccessToken
}

func doRequest(h http.Handler, token, method, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		req.Header.Set("content-type", "application/json")
	}
	if token != "" {
		req.Header.Set("authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestDeleteCompanyEndpoint(t *testing.T) {
	srv, h, token := testServer(t)
	c, _, err := srv.Store.UpsertCompany(context.Background(), "clutch.co", "Top Software Development Companies", "new")
	if err != nil {
		t.Fatal(err)
	}
	rec := doRequest(h, token, http.MethodDelete, "/api/v1/companies/"+c.ID, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("delete company = %d %s", rec.Code, rec.Body.String())
	}
	rec = doRequest(h, token, http.MethodDelete, "/api/v1/companies/"+c.ID, "")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("second delete = %d, want 404", rec.Code)
	}
}

func TestEmptyStateIsZeroed(t *testing.T) {
	srv, _, _ := testServer(t)
	st, err := srv.buildState(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if st.Onboarded || st.SetupStep != 0 || st.Paused {
		t.Fatalf("empty state should be fresh: %+v", st)
	}
	if len(st.Companies) != 0 || len(st.Offers) != 0 || len(st.Outbox) != 0 || len(st.Templates) != 0 {
		t.Fatal("empty database must not fabricate demo data")
	}
	if st.ICP.Industries == nil || st.Mailboxes == nil || st.Events == nil {
		t.Fatal("empty arrays must marshal as [], not null")
	}
}

func TestStaticFaviconAndLogo(t *testing.T) {
	_, h, _ := testServer(t)
	for _, path := range []string{"/favicon.svg", "/logo.svg"} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s = %d", path, rec.Code)
		}
		if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "image/svg+xml") {
			t.Fatalf("%s content-type = %q", path, ct)
		}
	}
}

func TestBackupExportImportEndpoints(t *testing.T) {
	srv, h, token := testServer(t)
	ctx := context.Background()
	if err := srv.Store.PutSecret(ctx, "SERPER_API_KEY", "restored-secret"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := srv.Store.UpsertCompany(ctx, "acme.com", "Acme", "new"); err != nil {
		t.Fatal(err)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/v1/backup/export", nil)
	req.Header.Set("authorization", "Bearer "+token)
	exported := httptest.NewRecorder()
	h.ServeHTTP(exported, req)
	if exported.Code != http.StatusOK {
		t.Fatalf("export = %d %s", exported.Code, exported.Body.String())
	}
	if exported.Body.Len() == 0 {
		t.Fatal("empty export")
	}

	if _, _, err := srv.Store.UpsertCompany(ctx, "junk.example", "Junk", "new"); err != nil {
		t.Fatal(err)
	}
	if err := srv.Store.PutSecret(ctx, "SERPER_API_KEY", "changed"); err != nil {
		t.Fatal(err)
	}

	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	part, err := mw.CreateFormFile("backup", "barney-backup.tar.gz")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write(exported.Body.Bytes()); err != nil {
		t.Fatal(err)
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}
	req = httptest.NewRequest(http.MethodPost, "/api/v1/backup/import", &body)
	req.Header.Set("content-type", mw.FormDataContentType())
	req.Header.Set("authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("import = %d %s", rec.Code, rec.Body.String())
	}
	if got := srv.Store.GetSecret(ctx, "SERPER_API_KEY"); got != "restored-secret" {
		t.Fatalf("secret after import = %q", got)
	}
	if _, err := srv.Store.CompanyByDomain(ctx, "acme.com"); err != nil {
		t.Fatalf("restored company missing: %v", err)
	}
	if _, err := srv.Store.CompanyByDomain(ctx, "junk.example"); err == nil {
		t.Fatal("post-export company survived import")
	}
}

func TestApplyUndoProductAndProject(t *testing.T) {
	srv, _, _ := testServer(t)
	ctx := context.Background()
	if err := srv.Store.SetSetting(ctx, "product", "new product"); err != nil {
		t.Fatal(err)
	}
	if err := srv.applyUndo(ctx, store.Undo{Target: "product", Key: "product", BeforeJSON: `"old product"`}); err != nil {
		t.Fatal(err)
	}
	var product string
	if err := srv.Store.GetSetting(ctx, "product", &product); err != nil || product != "old product" {
		t.Fatalf("product undo = %q (err=%v)", product, err)
	}
	project, err := srv.Store.ActiveProject(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := srv.Store.UpdateProject(ctx, project.ID, "New Name", "New description"); err != nil {
		t.Fatal(err)
	}
	snapshot, _ := json.Marshal(store.Project{ID: project.ID, Name: "Old Name", Description: "Old description"})
	if err := srv.applyUndo(ctx, store.Undo{Target: "project", Key: project.ID, BeforeJSON: string(snapshot)}); err != nil {
		t.Fatal(err)
	}
	restored, err := srv.Store.ActiveProject(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if restored.Name != "Old Name" || restored.Description != "Old description" {
		t.Fatalf("project undo = %+v", restored)
	}
}

func TestDiscoverEnqueuesExactlyOnce(t *testing.T) {
	_, h, token := testServer(t)
	post := func() *httptest.ResponseRecorder {
		return doRequest(h, token, http.MethodPost, "/api/v1/discover", "{}")
	}
	if rec := post(); rec.Code != http.StatusAccepted {
		t.Fatalf("first discover: %d %s", rec.Code, rec.Body.String())
	}
	if rec := post(); rec.Code != http.StatusConflict {
		t.Fatalf("second discover must be 409, got %d", rec.Code)
	}
}

// TestIntegrationChangeRefreshesProviders: saving/deleting a provider key must
// trigger the provider rebuild (so the change applies without a restart). LLM
// keys rebuild the live model too, so deleting one can disable chat immediately.
func TestIntegrationChangeRefreshesProviders(t *testing.T) {
	srv, h, token := testServer(t)
	calls := 0
	srv.RefreshProviders = func(_ context.Context) { calls++ }

	rec := doRequest(h, token, http.MethodPost, "/api/v1/integrations/SERPER_API_KEY", `{"value":"k"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("set serper key: %d %s", rec.Code, rec.Body.String())
	}
	if calls != 1 {
		t.Fatalf("refresh calls = %d, want 1 after setting a provider key", calls)
	}

	rec = doRequest(h, token, http.MethodDelete, "/api/v1/integrations/SERPER_API_KEY", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("delete serper key: %d %s", rec.Code, rec.Body.String())
	}
	if calls != 2 {
		t.Fatalf("refresh calls = %d, want 2 after deleting a provider key", calls)
	}

	rec = doRequest(h, token, http.MethodPost, "/api/v1/integrations/OPENAI_API_KEY", `{"value":"k"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("set openai key: %d %s", rec.Code, rec.Body.String())
	}
	if calls != 3 {
		t.Fatalf("refresh calls = %d, want 3 after setting an LLM key", calls)
	}

	rec = doRequest(h, token, http.MethodDelete, "/api/v1/integrations/OPENAI_API_KEY", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("delete openai key: %d %s", rec.Code, rec.Body.String())
	}
	if calls != 4 {
		t.Fatalf("refresh calls = %d, want 4 after deleting an LLM key", calls)
	}

}

func TestHealthAndStateHTTP(t *testing.T) {
	_, h, token := testServer(t)
	if rec := doRequest(h, "", http.MethodGet, "/healthz", ""); rec.Code != http.StatusOK {
		t.Fatalf("healthz: %d", rec.Code)
	}
	if rec := doRequest(h, "", http.MethodGet, "/api/v1/ui/state", ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("state without a token must be 401, got %d", rec.Code)
	}
	rec := doRequest(h, token, http.MethodGet, "/api/v1/ui/state", "")
	var state uiState
	if err := json.Unmarshal(rec.Body.Bytes(), &state); err != nil {
		t.Fatal(err)
	}
	if state.SetupStep != 0 || state.Onboarded {
		t.Fatalf("unexpected state: %+v", state)
	}
}

func TestChatDisabledWithoutModel(t *testing.T) {
	_, h, token := testServer(t)
	rec := doRequest(h, token, http.MethodPost, "/api/v1/chat", `{"message":"hi"}`)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("chat without a model should be 503, got %d", rec.Code)
	}
	if rec := doRequest(h, token, http.MethodGet, "/api/v1/chat/thread", ""); rec.Code != http.StatusOK {
		t.Fatalf("thread should read empty, got %d", rec.Code)
	}
}

func TestLoginRefreshRotationAndLogout(t *testing.T) {
	_, h, _ := testServer(t)

	if rec := doRequest(h, "", http.MethodPost, "/api/v1/auth/login", `{"username":"admin","password":"wrong"}`); rec.Code != http.StatusUnauthorized {
		t.Fatalf("wrong password must be 401, got %d", rec.Code)
	}

	rec := doRequest(h, "", http.MethodPost, "/api/v1/auth/login", `{"username":"admin","password":"secret-pass"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("login: %d %s", rec.Code, rec.Body.String())
	}
	cookies := rec.Result().Cookies()
	if len(cookies) == 0 || cookies[0].Name != refreshCookie || !cookies[0].HttpOnly {
		t.Fatalf("refresh cookie missing or not HttpOnly: %+v", cookies)
	}
	refresh := cookies[0].Value

	// The access token works on protected routes.
	var signed auth.SignedIn
	if err := json.Unmarshal(rec.Body.Bytes(), &signed); err != nil {
		t.Fatal(err)
	}
	if r := doRequest(h, signed.AccessToken, http.MethodGet, "/api/v1/auth/me", ""); r.Code != http.StatusOK {
		t.Fatalf("me: %d", r.Code)
	}

	// Refresh rotates the cookie.
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/refresh", nil)
	req.AddCookie(&http.Cookie{Name: refreshCookie, Value: refresh})
	rot := httptest.NewRecorder()
	h.ServeHTTP(rot, req)
	if rot.Code != http.StatusOK {
		t.Fatalf("refresh: %d %s", rot.Code, rot.Body.String())
	}
	newCookies := rot.Result().Cookies()
	if len(newCookies) == 0 || newCookies[0].Value == refresh {
		t.Fatal("refresh token was not rotated")
	}

	// Reusing the old refresh token fails.
	reuse := httptest.NewRequest(http.MethodPost, "/api/v1/auth/refresh", nil)
	reuse.AddCookie(&http.Cookie{Name: refreshCookie, Value: refresh})
	reuseRec := httptest.NewRecorder()
	h.ServeHTTP(reuseRec, reuse)
	if reuseRec.Code != http.StatusUnauthorized {
		t.Fatalf("reused refresh token must be 401, got %d", reuseRec.Code)
	}

	// Logout revokes the current token.
	out := httptest.NewRequest(http.MethodPost, "/api/v1/auth/logout", nil)
	out.AddCookie(&http.Cookie{Name: refreshCookie, Value: newCookies[0].Value})
	outRec := httptest.NewRecorder()
	h.ServeHTTP(outRec, out)
	if outRec.Code != http.StatusOK {
		t.Fatalf("logout: %d", outRec.Code)
	}
	after := httptest.NewRequest(http.MethodPost, "/api/v1/auth/refresh", nil)
	after.AddCookie(&http.Cookie{Name: refreshCookie, Value: newCookies[0].Value})
	afterRec := httptest.NewRecorder()
	h.ServeHTTP(afterRec, after)
	if afterRec.Code != http.StatusUnauthorized {
		t.Fatalf("logged-out token must be rejected, got %d", afterRec.Code)
	}
}

func TestProjectUpdateAndDeleteHTTP(t *testing.T) {
	srv, h, token := testServer(t)
	first, err := srv.Store.ActiveProject(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	rec := doRequest(h, token, http.MethodPatch, "/api/v1/projects/"+first.ID, `{"name":"Renamed","description":"Sells widgets"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("update: %d %s", rec.Code, rec.Body.String())
	}
	var updated struct {
		Project struct {
			Name        string `json:"name"`
			Description string `json:"description"`
		} `json:"project"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &updated); err != nil {
		t.Fatal(err)
	}
	if updated.Project.Name != "Renamed" || updated.Project.Description != "Sells widgets" {
		t.Fatalf("unexpected project: %+v", updated.Project)
	}

	if rec := doRequest(h, token, http.MethodDelete, "/api/v1/projects/"+first.ID, ""); rec.Code != http.StatusBadRequest {
		t.Fatalf("deleting the only project must be 400, got %d", rec.Code)
	}

	second, err := srv.Store.NewProject(context.Background(), "Second", "second.com")
	if err != nil {
		t.Fatal(err)
	}
	if rec := doRequest(h, token, http.MethodDelete, "/api/v1/projects/"+second.ID, ""); rec.Code != http.StatusOK {
		t.Fatalf("delete: %d %s", rec.Code, rec.Body.String())
	}
	active, err := srv.Store.ActiveProject(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if active.ID != first.ID {
		t.Fatalf("expected %s active after delete, got %s", first.ID, active.ID)
	}
}

// The Today checklist asks whether each step is done. A saved site and a filled
// ICP are facts even while the wizard is still at step 2, so they must report
// true instead of leaving the list at 0 of 4.
func TestStateReportsSiteAndICPBeforeCompletion(t *testing.T) {
	srv, h, token := testServer(t)
	ctx := context.Background()
	if err := srv.Store.SaveProject(ctx, "Acme", "acme.com"); err != nil {
		t.Fatal(err)
	}
	if err := srv.Store.SetSetting(ctx, "icp", store.ICP{Industries: []string{"SaaS"}, Titles: []string{"CTO"}}); err != nil {
		t.Fatal(err)
	}
	if err := srv.Store.SetSetting(ctx, "setup", store.Setup{Step: 2, Domain: "acme.com"}); err != nil {
		t.Fatal(err)
	}

	rec := doRequest(h, token, http.MethodGet, "/api/v1/ui/state", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("state: %d %s", rec.Code, rec.Body.String())
	}
	var state uiState
	if err := json.Unmarshal(rec.Body.Bytes(), &state); err != nil {
		t.Fatal(err)
	}
	if state.Onboarded {
		t.Fatal("the wizard is still at step 2")
	}
	if !state.SiteSet || !state.ICPSet {
		t.Fatalf("checklist facts missing: site=%v icp=%v", state.SiteSet, state.ICPSet)
	}
}

// Deleting a key from the dashboard must remove it from the store and clear its
// recorded test result; an environment value cannot be removed and must say so.
func TestDeleteIntegrationKey(t *testing.T) {
	srv, h, token := testServer(t)
	ctx := context.Background()
	if err := srv.Store.PutSecret(ctx, "SERPER_API_KEY", "sk-test"); err != nil {
		t.Fatal(err)
	}
	if err := srv.Store.SetSetting(ctx, "integration_tests", map[string]string{"SERPER_API_KEY": "ok"}); err != nil {
		t.Fatal(err)
	}

	if rec := doRequest(h, token, http.MethodDelete, "/api/v1/integrations/nope", ""); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown integration must be 404, got %d", rec.Code)
	}

	rec := doRequest(h, token, http.MethodDelete, "/api/v1/integrations/serper_api_key", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("delete: %d %s", rec.Code, rec.Body.String())
	}
	if got := srv.Store.GetSecret(ctx, "SERPER_API_KEY"); got != "" {
		t.Fatalf("secret survived delete: %q", got)
	}
	tests := map[string]string{}
	_ = srv.Store.GetSetting(ctx, "integration_tests", &tests)
	if _, ok := tests["SERPER_API_KEY"]; ok {
		t.Fatal("stale test result survived delete")
	}

	// An env-provided key stays live, and the response says so.
	t.Setenv("SERPER_API_KEY", "from-env")
	rec = doRequest(h, token, http.MethodDelete, "/api/v1/integrations/SERPER_API_KEY", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("delete env key: %d", rec.Code)
	}
	var out struct {
		Env     bool   `json:"env"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if !out.Env || !strings.Contains(out.Message, "environment") {
		t.Fatalf("env key must be reported as still set: %+v", out)
	}
}

func TestSetSendingHTTP(t *testing.T) {
	srv, h, token := testServer(t)
	ctx := context.Background()
	_, _, _, current, _, _ := srv.Store.Settings(ctx)
	current.Paused = true
	current.PauseReason = "operator"
	if err := srv.Store.SetSetting(ctx, "sending", current); err != nil {
		t.Fatal(err)
	}

	rec := doRequest(h, token, http.MethodPut, "/api/v1/sending",
		`{"daily_sends":25,"per_company_per_day":3,"bounce_kill":7.5,"max_credits":40,"quiet_start":"21:00","quiet_end":"06:00","timezone":"UTC","postal_address":"1 Main St","optout":"Reply no","catch_all":true,"stop_on_reply":false}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("put sending: %d %s", rec.Code, rec.Body.String())
	}
	_, _, _, saved, _, _ := srv.Store.Settings(ctx)
	if saved.DailySends != 25 || saved.PerCompanyDay != 3 || saved.BounceKill != 7.5 || saved.MaxCredits != 40 {
		t.Fatalf("limits not saved: %+v", saved)
	}
	if !saved.CatchAll || saved.StopOnReply || saved.PostalAddress != "1 Main St" || saved.OptOut != "Reply no" {
		t.Fatalf("flags/copy not saved: %+v", saved)
	}
	if !saved.RequireApproval || !saved.Paused || saved.PauseReason != "operator" {
		t.Fatalf("approval or pause state lost: %+v", saved)
	}

	rec = doRequest(h, token, http.MethodPut, "/api/v1/sending", `{"bounce_kill":101}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("out-of-range bounce kill must be 400, got %d", rec.Code)
	}
}

func TestSetOffersHTTP(t *testing.T) {
	srv, h, token := testServer(t)
	rec := doRequest(h, token, http.MethodPut, "/api/v1/offers",
		`{"offers":[{"id":"of1","name":"Capacity","on":true,"angle":"Fixed scope","signal":"HIRING_ROLE - engineering","proof":"shipped teams","cta":"15 minutes"}]}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("put offers: %d %s", rec.Code, rec.Body.String())
	}
	_, saved, _, _, _, _ := srv.Store.Settings(context.Background())
	if len(saved) != 1 || saved[0].Name != "Capacity" || !saved[0].On || saved[0].Signal == "" {
		t.Fatalf("offers not saved: %+v", saved)
	}
	rec = doRequest(h, token, http.MethodPut, "/api/v1/offers", `{"offers":[]}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("empty offers must be 400, got %d", rec.Code)
	}
}
