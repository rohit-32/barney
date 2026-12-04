package dataforseo

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestNotConfigured(t *testing.T) {
	if New("", "", 10) != nil {
		t.Fatal("missing credentials must return nil")
	}
	if New("user", "", 10) != nil {
		t.Fatal("missing password must return nil")
	}
}

func TestOrganicSERPAndCost(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "" {
			t.Error("basic auth missing")
		}
		_, _ = w.Write([]byte(`{"status_code":20000,"tasks":[{"status_code":20000,"cost":0.002,
			"result":[{"items":[
				{"type":"organic","rank_absolute":1,"title":"Acme","url":"https://acme.com"},
				{"type":"featured_snippet","rank_absolute":0,"title":"x","url":"https://x.com"},
				{"type":"organic","rank_absolute":2,"title":"Beta","url":"https://beta.com"}]}]}]}`))
	}))
	defer srv.Close()
	c := New("user", "pass", 1)
	c.BaseURL = srv.URL
	results, err := c.OrganicSERP(context.Background(), "crm for agencies", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 2 || results[0].URL != "https://acme.com" {
		t.Fatalf("unexpected results: %+v", results)
	}
	if c.Spent() < 0.0019 {
		t.Fatalf("cost not tracked: %v", c.Spent())
	}
}

func TestBudgetStopsRun(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"status_code":20000,"tasks":[{"status_code":20000,"cost":5,"result":[]}]}`))
	}))
	defer srv.Close()
	c := New("user", "pass", 1)
	c.BaseURL = srv.URL
	if _, err := c.OrganicSERP(context.Background(), "x", "", ""); err != BudgetError {
		t.Fatalf("want BudgetError, got %v", err)
	}
}

func TestRankedKeywords(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"status_code":20000,"tasks":[{"status_code":20000,"cost":0.01,
			"result":[{"items":[
				{"keyword_data":{"keyword":"crm","search_volume":900},"ranked_serp_element":{"rank_absolute":4}},
				{"keyword_data":{"keyword":"crm software","search_volume":300},"ranked_serp_element":{"rank_absolute":9}}]}]}]}`))
	}))
	defer srv.Close()
	c := New("user", "pass", 5)
	c.BaseURL = srv.URL
	kws, err := c.RankedKeywords(context.Background(), "acme.com", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(kws) != 2 || kws[0].Keyword != "crm" || kws[0].Position != 4 {
		t.Fatalf("unexpected keywords: %+v", kws)
	}
}
