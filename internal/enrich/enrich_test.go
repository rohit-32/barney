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
