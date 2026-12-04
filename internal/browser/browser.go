// Package browser renders public pages. Chrome (via CDP) is used when a
// browser is available so JS-built sites are profiled correctly; otherwise the
// plain HTTP client is the fallback and callers keep working.
package browser

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"syscall"
	"time"
)

// Page is what a renderer returns.
type Page struct {
	URL   string
	HTML  string
	Title string
	Final bool // true when a real browser rendered it
}

// Options tunes one render.
type Options struct {
	Timeout    time.Duration
	MaxBytes   int64
	BlockMedia bool
}

// Renderer renders a URL to HTML.
type Renderer interface {
	Render(ctx context.Context, rawURL string, opts Options) (Page, error)
	Available() bool
	Name() string
}

// Config is resolved from the environment at boot.
type Config struct {
	CDPURL    string
	ChromeBin string
	Headless  bool
}

// ConfigFromEnv reads BARNEY_CDP_URL, BARNEY_CHROME and BARNEY_CHROME_HEADLESS.
func ConfigFromEnv() Config {
	headless := strings.ToLower(strings.TrimSpace(os.Getenv("BARNEY_CHROME_HEADLESS"))) != "false"
	bin := strings.TrimSpace(os.Getenv("BARNEY_CHROME"))
	if bin == "" {
		for _, candidate := range []string{"google-chrome", "google-chrome-stable", "chromium", "chromium-browser", "chrome"} {
			if p, err := execLookPath(candidate); err == nil {
				bin = p
				break
			}
		}
	}
	return Config{CDPURL: strings.TrimSpace(os.Getenv("BARNEY_CDP_URL")), ChromeBin: bin, Headless: headless}
}

// Recognised reports whether any browser is configured.
func (c Config) Recognised() bool { return c.CDPURL != "" || c.ChromeBin != "" }

// Renderer interface compliance check for the fallback.
type httpRenderer struct{ client *http.Client }

// New returns a Chrome renderer when one is configured, else the HTTP
// fallback. It never fails: a missing browser degrades rather than blocks boot.
func New(cfg Config, fallback *http.Client) Renderer {
	fallbackRenderer := &httpRenderer{client: safeClient(fallback)}
	if !cfg.Recognised() {
		return fallbackRenderer
	}
	b, err := newChrome(cfg)
	if err != nil {
		return &degraded{err: err, fallback: fallbackRenderer}
	}
	return b
}

// degraded keeps the reason a browser could not start so /ui/state can report
// it, while still rendering through HTTP.
type degraded struct {
	err      error
	fallback *httpRenderer
}

func (d *degraded) Available() bool { return false }
func (d *degraded) Name() string    { return "http (chrome unavailable: " + d.err.Error() + ")" }
func (d *degraded) Render(ctx context.Context, raw string, opts Options) (Page, error) {
	return d.fallback.Render(ctx, raw, opts)
}

func safeClient(base *http.Client) *http.Client {
	if base != nil {
		return base
	}
	dialer := &net.Dialer{
		Timeout: 10 * time.Second,
		Control: func(_, address string, _ syscall.RawConn) error {
			host, _, err := net.SplitHostPort(address)
			if err != nil {
				return err
			}
			ip := net.ParseIP(host)
			if ip == nil || BlockedIP(ip) {
				return fmt.Errorf("ssrf: blocked address %s", address)
			}
			return nil
		},
	}
	return &http.Client{
		Transport: &http.Transport{DialContext: dialer.DialContext, TLSHandshakeTimeout: 10 * time.Second, ResponseHeaderTimeout: 15 * time.Second},
		Timeout:   25 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 3 {
				return errors.New("too many redirects")
			}
			return ValidatePublicURL(req.URL)
		},
	}
}

// BlockedIP reports loopback, private, link-local and metadata addresses.
func BlockedIP(ip net.IP) bool {
	return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() ||
		ip.IsLinkLocalMulticast() || ip.IsUnspecified() || ip.IsMulticast() ||
		ip.Equal(net.ParseIP("169.254.169.254"))
}

// ValidatePublicURL rejects non-http schemes and private hosts by name.
func ValidatePublicURL(u *url.URL) error {
	if u.Scheme != "http" && u.Scheme != "https" {
		return fmt.Errorf("ssrf: scheme %q", u.Scheme)
	}
	host := strings.ToLower(u.Hostname())
	if host == "" || host == "localhost" || strings.HasSuffix(host, ".local") || strings.HasSuffix(host, ".internal") {
		return fmt.Errorf("ssrf: host %q", host)
	}
	if ip := net.ParseIP(host); ip != nil && BlockedIP(ip) {
		return fmt.Errorf("ssrf: address %q", host)
	}
	return nil
}

func (h *httpRenderer) Available() bool { return true }
func (h *httpRenderer) Name() string    { return "http" }

func (h *httpRenderer) Render(ctx context.Context, raw string, opts Options) (Page, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return Page{}, err
	}
	if u.Scheme == "" {
		u, err = url.Parse("https://" + raw)
		if err != nil {
			return Page{}, err
		}
	}
	if err := ValidatePublicURL(u); err != nil {
		return Page{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return Page{}, err
	}
	req.Header.Set("User-Agent", "Barney2/1.0 (+self-hosted outreach; profile only)")
	req.Header.Set("Accept", "text/html,application/xhtml+xml")
	res, err := h.client.Do(req)
	if err != nil {
		return Page{}, err
	}
	defer res.Body.Close()
	limit := opts.MaxBytes
	if limit <= 0 {
		limit = 2 << 20
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, limit))
	if err != nil {
		return Page{}, err
	}
	final := res.Request.URL.String()
	if res.StatusCode >= 400 {
		return Page{URL: final, HTML: string(body), Final: false}, fmt.Errorf("http %d", res.StatusCode)
	}
	return Page{URL: final, HTML: string(body), Final: false}, nil
}

func execLookPath(name string) (string, error) {
	for _, dir := range strings.Split(os.Getenv("PATH"), string(os.PathListSeparator)) {
		if dir == "" {
			continue
		}
		p := dir + string(os.PathSeparator) + name
		if info, err := os.Stat(p); err == nil && !info.IsDir() && info.Mode()&0o111 != 0 {
			return p, nil
		}
	}
	return "", fmt.Errorf("%s not found in PATH", name)
}

// semaphore keeps concurrent Chrome tabs bounded.
type semaphore chan struct{}

func newSemaphore(n int) semaphore { return make(semaphore, n) }

func (s semaphore) acquire(ctx context.Context) error {
	select {
	case s <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s semaphore) release() { <-s }
