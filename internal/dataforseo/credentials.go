package dataforseo

import (
	"encoding/base64"
	"strings"
)

// NormalizeCredentials accepts either the normal login/password pair, a
// combined "login:password" value, or its base64 encoding (optionally prefixed
// with "Basic "). DataForSEO's HTTP auth is Basic base64(login:password), so
// pasting the encoded header value works too.
func NormalizeCredentials(login, password string) (string, string) {
	login = strings.TrimSpace(login)
	password = strings.TrimSpace(password)

	if l, p, ok := decodeCombined(login); ok {
		return l, p
	}
	if l, p, ok := decodeCombined(password); ok && (login == "" || login == l) {
		return l, p
	}
	if l, p, found := strings.Cut(login, ":"); found && l != "" && p != "" && password == "" {
		return l, p
	}
	return login, password
}

func decodeCombined(value string) (string, string, bool) {
	if value == "" {
		return "", "", false
	}
	v := strings.TrimSpace(value)
	if len(v) >= 6 && strings.EqualFold(v[:6], "basic ") {
		v = strings.TrimSpace(v[6:])
	}
	compact := strings.Join(strings.Fields(v), "")
	if compact == "" {
		return "", "", false
	}
	encodings := []*base64.Encoding{
		base64.StdEncoding, base64.RawStdEncoding,
		base64.URLEncoding, base64.RawURLEncoding,
	}
	for _, enc := range encodings {
		decoded, err := enc.DecodeString(compact)
		if err != nil {
			continue
		}
		l, p, found := strings.Cut(string(decoded), ":")
		if found && l != "" && p != "" {
			return l, p, true
		}
	}
	return "", "", false
}
