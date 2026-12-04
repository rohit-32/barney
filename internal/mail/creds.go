package mail

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// Credential is the encrypted JSON blob behind mailboxes.credential_name.
// SMTP+IMAP, Gmail API and Microsoft Graph variants share the struct.
type Credential struct {
	Host         string `json:"host,omitempty"`
	Port         int    `json:"port,omitempty"`
	Username     string `json:"username,omitempty"`
	Password     string `json:"password,omitempty"`
	TLS          bool   `json:"tls,omitempty"`
	IMAPHost     string `json:"imap_host,omitempty"`
	IMAPPort     int    `json:"imap_port,omitempty"`
	RefreshToken string `json:"refresh_token,omitempty"`
	ClientID     string `json:"client_id,omitempty"`
	ClientSecret string `json:"client_secret,omitempty"`
	TenantID     string `json:"tenant_id,omitempty"`
}

// ParseCredential decodes a stored credential and fills provider defaults.
// It rejects a blob with no usable authentication.
func ParseCredential(provider, raw string) (Credential, error) {
	var c Credential
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return c, errors.New("mail: empty credential")
	}
	if err := json.Unmarshal([]byte(raw), &c); err != nil {
		return c, fmt.Errorf("mail: credential json: %w", err)
	}
	switch strings.ToLower(provider) {
	case "smtp":
		if c.Host == "" || c.Username == "" || c.Password == "" {
			return c, errors.New("mail: smtp needs host, username and password")
		}
	case "gmail":
		if c.RefreshToken != "" {
			if c.ClientID == "" {
				return c, errors.New("mail: gmail oauth needs client_id")
			}
		} else {
			if c.Host == "" {
				c.Host = "smtp.gmail.com"
			}
			if c.Port == 0 {
				c.Port = 587
			}
			if c.IMAPHost == "" {
				c.IMAPHost = "imap.gmail.com"
			}
			if c.IMAPPort == 0 {
				c.IMAPPort = 993
			}
			if c.Username == "" || c.Password == "" {
				return c, errors.New("mail: gmail needs username and app password (or a refresh token)")
			}
		}
	case "microsoft":
		if c.RefreshToken == "" || c.ClientID == "" {
			return c, errors.New("mail: microsoft needs refresh_token and client_id")
		}
		if c.TenantID == "" {
			c.TenantID = "common"
		}
	case "mock":
		// no authentication
	default:
		return c, fmt.Errorf("mail: unknown provider %q", provider)
	}
	if c.Port == 0 {
		c.Port = 587
	}
	if c.IMAPPort == 0 {
		c.IMAPPort = 993
	}
	if c.IMAPHost == "" {
		c.IMAPHost = c.Host
	}
	return c, nil
}

// EncodeCredential is used by the API/tests to store a blob.
func EncodeCredential(c Credential) (string, error) {
	b, err := json.Marshal(c)
	return string(b), err
}

// FormatHostPort is a small helper for credential forms ("host:port").
func FormatHostPort(host string, port int) string {
	if port == 0 {
		return host
	}
	return host + ":" + strconv.Itoa(port)
}
