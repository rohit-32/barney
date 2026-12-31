package enrich

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestDomainSearchEnvelopeAndPaging(t *testing.T) {
	requests := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		if r.Header.Get("x-api-key") != "key" {
			t.Errorf("missing api key header")
		}
		switch {
		case r.URL.Path == "/api/v3/domain-search/batch" && r.Method == http.MethodPost:
			_, _ = w.Write([]byte(`{"success":true,"data":{"batchId":"b1"},"meta":{"credits_used":2}}`))
		case r.URL.Path == "/api/v3/domain-search/batch/b1":
			_, _ = w.Write([]byte(`{"success":true,"data":{"status":"completed"},"meta":{}}`))
		case r.URL.Path == "/api/v3/domain-search/batch/b1/results":
			_, _ = w.Write([]byte(`{"success":true,"data":{"results":[
				{"first_name":"Ada","last_name":"Lovelace","title":"CTO","email":"ada@acme.com","linkedin_url":"https://linkedin.com/in/ada"},
				{"name":"Grace Hopper","job_title":"VP Engineering","work_email":"grace@acme.com"}]},"meta":{"credits_used":3}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c := New(srv.URL, "key", 100)
	c.PollInterval = time.Millisecond
	people, err := c.DomainSearch(context.Background(), []string{"acme.com"}, 5)
	if err != nil {
		t.Fatal(err)
	}
	if len(people) != 2 {
		t.Fatalf("want 2 people, got %d: %+v", len(people), people)
	}
	if people[0].Name != "Ada Lovelace" || people[0].Email != "ada@acme.com" || people[1].Title != "VP Engineering" {
		t.Fatalf("unexpected people: %+v", people)
	}
	if c.Spent() != 5 {
		t.Fatalf("want 5 credits spent, got %v", c.Spent())
	}
	if requests < 3 {
		t.Fatalf("expected batch, poll and results requests, got %d", requests)
	}
}

func TestInsufficientCreditsIsFatal(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusPaymentRequired)
		_, _ = w.Write([]byte(`{"success":false,"message":"insufficient credits","meta":{"credits_remaining":0}}`))
	}))
	defer srv.Close()
	c := New(srv.URL, "key", 100)
	_, err := c.DomainSearch(context.Background(), []string{"acme.com"}, 5)
	if _, ok := err.(*InsufficientCreditsError); !ok {
		t.Fatalf("want InsufficientCreditsError, got %v", err)
	}
}

func TestCreditCapStopsRun(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"success":true,"data":{"batchId":"b1"},"meta":{"credits_used":500}}`))
	}))
	defer srv.Close()
	c := New(srv.URL, "key", 100)
	if _, err := c.DomainSearch(context.Background(), []string{"acme.com"}, 5); err != CreditCapError {
		t.Fatalf("want CreditCapError, got %v", err)
	}
}

func TestVerifyStatus(t *testing.T) {
	cases := []struct {
		result, status, email, prospect string
	}{
		{"valid", "deliverable", "verified", "verified"},
		{"risky", "catch_all", "risky", "risky"},
		{"invalid", "undeliverable", "invalid", "invalid"},
		{"unknown", "", "unknown", "new"},
	}
	for _, c := range cases {
		email, prospect := VerifyStatus(c.result, c.status)
		if email != c.email || prospect != c.prospect {
			t.Errorf("VerifyStatus(%q,%q) = %q,%q want %q,%q", c.result, c.status, email, prospect, c.email, c.prospect)
		}
	}
}

func TestPeopleFromDataToleratesShapes(t *testing.T) {
	raw := json.RawMessage(`[{"name":"A","email":"a@x.com"},{"full_name":"B","email_address":"b@x.com"}]`)
	people := peopleFromData(raw)
	if len(people) != 2 || people[1].Name != "B" {
		t.Fatalf("unexpected parse: %+v", people)
	}
	if p := peopleFromData(json.RawMessage(`{"data":{"people":[{"fullName":"C"}]}}`)); len(p) != 1 || p[0].Name != "C" {
		t.Fatalf("nested shape not parsed: %+v", p)
	}
	if !strings.Contains(people[0].Email, "@") {
		t.Fatal("email lost")
	}
}

func TestSearchLeadsSendsTitleFiltersAndParsesResults(t *testing.T) {
	var filters map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v3/lead-finder/search" || r.Method != http.MethodPost {
			http.NotFound(w, r)
			return
		}
		var body struct {
			Filters        map[string]any `json:"filters"`
			ExcludeFilters map[string]any `json:"excludeFilters"`
			Page           int            `json:"page"`
			PageSize       int            `json:"pageSize"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		filters = body.Filters
		if body.Page != 1 || body.PageSize != 25 {
			t.Errorf("page=%d pageSize=%d", body.Page, body.PageSize)
		}
		if len(body.ExcludeFilters) == 0 {
			t.Errorf("excludeFilters missing")
		}
		_, _ = w.Write([]byte(`{"success":true,"data":{"results":[
			{"id":"enc_1","firstName":"Ada","lastName":"Lovelace","jobTitle":"CTO","jobLevel":"C-Team","jobFunction":"Engineering","domain":"acme.com","linkedinUrl":"https://linkedin.com/in/ada"}
		],"pagination":{"hasMore":true}},"meta":{"credits_used":2}}`))
	}))
	defer srv.Close()

	c := New(srv.URL, "key", 100)
	leads, hasMore, err := c.SearchLeads(context.Background(), LeadSearchQuery{
		Domains: []string{"acme.com"}, Titles: []string{"CTO"}, Levels: []string{"C-Team"},
		ExcludeTitles: []string{"intern"}, Page: 1, PageSize: 25,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(leads) != 1 || leads[0].ID != "enc_1" || leads[0].Name != "Ada Lovelace" || leads[0].Title != "CTO" || leads[0].LinkedIn == "" {
		t.Fatalf("leads = %+v", leads)
	}
	if !hasMore {
		t.Fatal("hasMore should be true")
	}
	if filters["domain"] == nil || filters["jobTitle"] == nil || filters["jobLevel"] == nil {
		t.Fatalf("filters = %+v", filters)
	}
	if c.Spent() != 2 {
		t.Fatalf("spent = %v, want 2", c.Spent())
	}
}

func TestRevealEmailsPollsJobAndParsesEmails(t *testing.T) {
	polls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/v3/lead-finder/reveal" && r.Method == http.MethodPost:
			_, _ = w.Write([]byte(`{"success":true,"data":{"jobId":"rj_1"},"meta":{}}`))
		case r.URL.Path == "/api/v3/lead-finder/reveal-jobs/rj_1":
			polls++
			if polls == 1 {
				_, _ = w.Write([]byte(`{"success":true,"data":{"status":"pending"},"meta":{}}`))
				return
			}
			_, _ = w.Write([]byte(`{"success":true,"data":{"status":"completed","results":{"revealed":[
				{"id":"enc_1","emailAddress":"ada@acme.com"}
			],"newlyRevealed":1}},"meta":{}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c := New(srv.URL, "key", 100)
	c.PollInterval = time.Millisecond
	emails, err := c.RevealEmails(context.Background(), []string{"enc_1"})
	if err != nil {
		t.Fatal(err)
	}
	if emails["enc_1"] != "ada@acme.com" {
		t.Fatalf("emails = %+v", emails)
	}
	if polls < 2 {
		t.Fatalf("polled %d times, want >= 2", polls)
	}
	if c.Spent() != 10 {
		t.Fatalf("spent = %v, want 10", c.Spent())
	}
	c.ResetSpend()
	if c.Spent() != 0 {
		t.Fatalf("spent after reset = %v, want 0", c.Spent())
	}
}

func TestFindEmailAndNoEmailDomainSearch(t *testing.T) {
	var includeEmail any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v3/email-finder":
			_, _ = w.Write([]byte(`{"success":true,"data":{"found":true,"email":"ada@acme.com"},"meta":{"creditsUsed":10}}`))
		case "/api/v3/domain-search/batch":
			if r.Method == http.MethodPost {
				var body map[string]any
				_ = json.NewDecoder(r.Body).Decode(&body)
				includeEmail = body["includeEmail"]
				_, _ = w.Write([]byte(`{"success":true,"data":{"batchId":"b1"},"meta":{"credits_used":1}}`))
			} else {
				http.NotFound(w, r)
			}
		case "/api/v3/domain-search/batch/b1":
			_, _ = w.Write([]byte(`{"success":true,"data":{"status":"completed"},"meta":{}}`))
		case "/api/v3/domain-search/batch/b1/results":
			_, _ = w.Write([]byte(`{"success":true,"data":{"results":[{"name":"Ada Lovelace","title":"CTO"}]},"meta":{}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c := New(srv.URL, "key", 100)
	email, found, err := c.FindEmail(context.Background(), "Ada", "Lovelace", "acme.com")
	if err != nil || !found || email != "ada@acme.com" {
		t.Fatalf("FindEmail = %q, %v, %v", email, found, err)
	}
	people, err := c.DomainSearchNoEmail(context.Background(), []string{"acme.com"}, 5)
	if err != nil || len(people) != 1 || people[0].Title != "CTO" {
		t.Fatalf("DomainSearchNoEmail = %+v, %v", people, err)
	}
	if includeEmail != false {
		t.Fatalf("includeEmail = %v, want false", includeEmail)
	}
}

func TestIsUnsupportedClassifiesAPIStatus(t *testing.T) {
	if !IsUnsupported(&APIError{Status: http.StatusNotFound}) || !IsUnsupported(&APIError{Status: http.StatusForbidden}) {
		t.Fatal("404/403 must be unsupported")
	}
	if IsUnsupported(&APIError{Status: http.StatusBadRequest}) || IsUnsupported(CreditCapError) {
		t.Fatal("400 and credit errors are not unsupported")
	}
}
