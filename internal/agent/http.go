package agent

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"syscall"
	"time"

	"github.com/oc-products/barney/internal/browser"
)

// SafeClient refuses connection to loopback, private, link-local and metadata
// addresses at dial time, which also covers DNS rebinding and redirects.
func SafeClient() *http.Client {
	dialer := &net.Dialer{
		Timeout:   10 * time.Second,
		KeepAlive: 30 * time.Second,
		Control: func(network, address string, _ syscall.RawConn) error {
			host, _, err := net.SplitHostPort(address)
			if err != nil {
				return err
			}
			ip := net.ParseIP(host)
			if ip == nil || blockedIP(ip) {
				return fmt.Errorf("ssrf: blocked address %s", address)
			}
			return nil
		},
	}
	transport := &http.Transport{
		DialContext:           dialer.DialContext,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: 15 * time.Second,
		MaxIdleConns:          20,
		TLSClientConfig:       &tls.Config{MinVersion: tls.VersionTLS12},
	}
	return &http.Client{
		Transport: transport,
		Timeout:   25 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 3 {
				return errors.New("too many redirects")
			}
			return validatePublicURL(req.URL)
		},
	}
}

func blockedIP(ip net.IP) bool {
	return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() ||
		ip.IsLinkLocalMulticast() || ip.IsUnspecified() || ip.IsMulticast() ||
		ip.Equal(net.ParseIP("169.254.169.254"))
}

// validatePublicURL rejects non-http schemes and private hosts by name.
func validatePublicURL(u *url.URL) error {
	if u.Scheme != "http" && u.Scheme != "https" {
		return fmt.Errorf("ssrf: scheme %q", u.Scheme)
	}
	host := strings.ToLower(u.Hostname())
	if host == "" || host == "localhost" || strings.HasSuffix(host, ".local") || strings.HasSuffix(host, ".internal") {
		return fmt.Errorf("ssrf: host %q", host)
	}
	if ip := net.ParseIP(host); ip != nil && blockedIP(ip) {
		return fmt.Errorf("ssrf: address %q", host)
	}
	return nil
}

// FetchPublic retrieves a public HTML page with a size cap. It is also used by
// the setup wizard, which runs without the graph.
func FetchPublic(ctx context.Context, client *http.Client, raw string) (string, string, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return "", "", err
	}
	if u.Scheme == "" {
		u, err = url.Parse("https://" + raw)
		if err != nil {
			return "", "", err
		}
	}
	if err := validatePublicURL(u); err != nil {
		return "", "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return "", "", err
	}
	req.Header.Set("User-Agent", "Barney2/1.0 (+self-hosted outreach; profile only)")
	req.Header.Set("Accept", "text/html,application/xhtml+xml")
	res, err := client.Do(req)
	if err != nil {
		return "", "", err
	}
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body, 2<<20))
	if err != nil {
		return "", "", err
	}
	if res.StatusCode >= 400 {
		return string(body), res.Request.URL.String(), fmt.Errorf("http %d", res.StatusCode)
	}
	return string(body), res.Request.URL.String(), nil
}

// Fetch retrieves a page. It uses the browser when one is configured, so
// JS-built sites are profiled from their rendered DOM; otherwise it falls back
// to the SSRF-guarded HTTP client.
func (a *Agent) Fetch(ctx context.Context, raw string) (string, string, error) {
	if a.Browser != nil && a.Browser.Available() {
		page, err := a.Browser.Render(ctx, raw, browser.Options{Timeout: 20 * time.Second})
		if err == nil && page.HTML != "" {
			return page.HTML, page.URL, nil
		}
	}
	return FetchPublic(ctx, a.HTTP, raw)
}
