// Package domain holds identifier and normalisation helpers shared by the
// store, the API and the agent.
package domain

import (
	"crypto/rand"
	"encoding/hex"
	"net/mail"
	"net/url"
	"strings"
)

const idAlphabet = "0123456789abcdefghijklmnopqrstuvwxyz"

// NewID returns a short, URL-safe identifier with a stable prefix, e.g.
// "c_9f2a1b7c4d". Random, not sequential: ids appear in URLs.
func NewID(prefix string) string {
	buf := make([]byte, 8)
	if _, err := rand.Read(buf); err != nil {
		// crypto/rand cannot fail on supported platforms; a fixed id is worse
		// than a panic only if it silently collides, so panic.
		panic("domain: crypto/rand: " + err.Error())
	}
	return prefix + "_" + hex.EncodeToString(buf)
}

// NormalizeDomain accepts a bare domain, host or URL and returns a lower-case
// host without "www.", port or trailing dot. It rejects strings that cannot be
// a public registrable host, which keeps directory links and junk out of the
// pipeline.
func NormalizeDomain(raw string) (string, bool) {
	s := strings.TrimSpace(strings.ToLower(raw))
	if s == "" {
		return "", false
	}
	if strings.Contains(s, "://") {
		u, err := url.Parse(s)
		if err != nil {
			return "", false
		}
		s = u.Hostname()
	} else if strings.ContainsAny(s, "/?#") {
		u, err := url.Parse("https://" + s)
		if err != nil {
			return "", false
		}
		s = u.Hostname()
	}
	s = strings.TrimSuffix(strings.TrimPrefix(s, "www."), ".")
	if s == "" || strings.ContainsAny(s, " @") {
		return "", false
	}
	labels := strings.Split(s, ".")
	if len(labels) < 2 {
		return "", false
	}
	for _, l := range labels {
		if l == "" || len(l) > 63 {
			return "", false
		}
	}
	tld := labels[len(labels)-1]
	if len(tld) < 2 {
		return "", false
	}
	// Reject file extensions and obvious directory hosts.
	switch tld {
	case "pdf", "png", "jpg", "jpeg", "gif", "zip", "svg", "webp", "doc", "docx", "xls", "xlsx":
		return "", false
	}
	for _, junk := range []string{"linkedin.com", "facebook.com", "twitter.com", "x.com", "instagram.com", "youtube.com", "crunchbase.com", "glassdoor.com", "indeed.com", "wikipedia.org"} {
		if s == junk || strings.HasSuffix(s, "."+junk) {
			return "", false
		}
	}
	return s, true
}

// NormalizeEmail trims and lower-cases an address.
func NormalizeEmail(raw string) string {
	return strings.ToLower(strings.TrimSpace(raw))
}

// ValidEmail reports whether s parses as a single mailbox address.
func ValidEmail(s string) bool {
	addr, err := mail.ParseAddress(strings.TrimSpace(s))
	return err == nil && addr.Address == strings.TrimSpace(s) && strings.Contains(addr.Address, "@")
}

// DomainOf returns the part of an email after "@", normalised.
func DomainOf(email string) string {
	i := strings.LastIndex(email, "@")
	if i < 0 {
		return ""
	}
	d, _ := NormalizeDomain(email[i+1:])
	return d
}

// TitleCase turns a signal code like "TECH_STACK" into "Tech stack".
func TitleCase(code string) string {
	words := strings.Split(strings.ToLower(strings.ReplaceAll(code, "_", " ")), " ")
	if len(words) == 0 {
		return code
	}
	words[0] = strings.ToUpper(words[0][:1]) + words[0][1:]
	return strings.Join(words, " ")
}
