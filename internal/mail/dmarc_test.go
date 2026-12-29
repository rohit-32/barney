package mail

import (
	"context"
	"errors"
	"testing"
)

func TestValidDMARC(t *testing.T) {
	cases := []struct {
		name    string
		records []string
		want    bool
	}{
		{"valid none", []string{"v=DMARC1; p=none; rua=mailto:dmarc@example.com"}, true},
		{"valid reject", []string{"v=DMARC1;p=reject;"}, true},
		{"skip non-dmarc then valid", []string{"google-site-verification=abc", "v=DMARC1; p=quarantine"}, true},
		{"missing", nil, false},
		{"wrong version", []string{"v=DMARC2; p=none"}, false},
		{"missing policy", []string{"v=DMARC1; rua=mailto:dmarc@example.com"}, false},
		{"bad policy", []string{"v=DMARC1; p=allow"}, false},
	}
	for _, c := range cases {
		if got := validDMARC(c.records); got != c.want {
			t.Errorf("%s: validDMARC(%q) = %v, want %v", c.name, c.records, got, c.want)
		}
	}
}

func TestCheckDMARC(t *testing.T) {
	old := lookupTXT
	defer func() { lookupTXT = old }()

	var lookedUp string
	lookupTXT = func(_ context.Context, host string) ([]string, error) {
		lookedUp = host
		return []string{"v=DMARC1; p=none"}, nil
	}
	if !CheckDMARC(context.Background(), "OutworldBuilds.xyz") {
		t.Fatal("valid record should be detected")
	}
	if lookedUp != "_dmarc.outworldbuilds.xyz" {
		t.Fatalf("looked up %q", lookedUp)
	}

	lookupTXT = func(context.Context, string) ([]string, error) { return nil, errors.New("no such host") }
	if CheckDMARC(context.Background(), "outworlddev.xyz") {
		t.Fatal("lookup failure must count as missing")
	}
}
