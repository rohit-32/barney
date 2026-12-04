package mail

import "testing"

func TestParseCredentialVariants(t *testing.T) {
	smtp, err := ParseCredential("smtp", `{"host":"smtp.example.com","port":587,"username":"u@example.com","password":"p"}`)
	if err != nil {
		t.Fatal(err)
	}
	if smtp.IMAPHost != "smtp.example.com" || smtp.IMAPPort != 993 {
		t.Fatalf("imap defaults missing: %+v", smtp)
	}

	gmail, err := ParseCredential("gmail", `{"username":"me@gmail.com","password":"app-pass"}`)
	if err != nil {
		t.Fatal(err)
	}
	if gmail.Host != "smtp.gmail.com" || gmail.Port != 587 || gmail.IMAPHost != "imap.gmail.com" || gmail.IMAPPort != 993 {
		t.Fatalf("gmail defaults wrong: %+v", gmail)
	}

	oauth, err := ParseCredential("gmail", `{"refresh_token":"r","client_id":"c","client_secret":"s"}`)
	if err != nil {
		t.Fatal(err)
	}
	if oauth.RefreshToken != "r" || oauth.ClientID != "c" {
		t.Fatalf("gmail oauth not parsed: %+v", oauth)
	}

	ms, err := ParseCredential("microsoft", `{"refresh_token":"r","client_id":"c"}`)
	if err != nil {
		t.Fatal(err)
	}
	if ms.TenantID != "common" {
		t.Fatalf("microsoft tenant default: %+v", ms)
	}

	if _, err := ParseCredential("smtp", `{"host":"smtp.example.com"}`); err == nil {
		t.Fatal("smtp without credentials must be rejected")
	}
	if _, err := ParseCredential("gmail", `{"refresh_token":"r"}`); err == nil {
		t.Fatal("gmail oauth without client_id must be rejected")
	}
}

func TestClassifyInbound(t *testing.T) {
	if kind, _ := Classify("mailer-daemon@example.com", "Undeliverable", ""); kind != "bounce" {
		t.Fatalf("want bounce, got %s", kind)
	}
	if kind, _ := Classify("p@acme.com", "Re: hello", "No thanks, unsubscribe me"); kind != "optout" {
		t.Fatalf("want optout, got %s", kind)
	}
	if kind, intent := Classify("p@acme.com", "Re: hello", "Interested, tell me more"); kind != "reply" || intent != "interested" {
		t.Fatalf("want interested reply, got %s/%s", kind, intent)
	}
}
