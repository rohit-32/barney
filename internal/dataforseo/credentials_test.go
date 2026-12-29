package dataforseo

import (
	"encoding/base64"
	"testing"
)

func TestNormalizeCredentials(t *testing.T) {
	encoded := base64.StdEncoding.EncodeToString([]byte("user@example.com:secret"))
	cases := []struct {
		name                string
		login, password     string
		wantLogin, wantPass string
	}{
		{"raw pair", "user@example.com", "secret", "user@example.com", "secret"},
		{"combined plain", "user@example.com:secret", "", "user@example.com", "secret"},
		{"base64", encoded, "", "user@example.com", "secret"},
		{"base64 with basic prefix", "Basic " + encoded, "ignored", "user@example.com", "secret"},
		{"base64 in password", "user@example.com", encoded, "user@example.com", "secret"},
		{"unpadded base64", base64.RawStdEncoding.EncodeToString([]byte("user@example.com:secret")), "", "user@example.com", "secret"},
		{"plain password looks base64", "user@example.com", "YWJjZA==", "user@example.com", "YWJjZA=="},
		{"missing password", "user@example.com", "", "user@example.com", ""},
		{"empty", "", "", "", ""},
	}
	for _, c := range cases {
		gotLogin, gotPass := NormalizeCredentials(c.login, c.password)
		if gotLogin != c.wantLogin || gotPass != c.wantPass {
			t.Errorf("%s: got (%q, %q), want (%q, %q)", c.name, gotLogin, gotPass, c.wantLogin, c.wantPass)
		}
	}
}
