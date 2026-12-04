// Package auth issues and verifies access JWTs and rotating refresh tokens.
// Credentials live in the environment; there is no user table in v1.
package auth

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/oc-products/barney/internal/store"
)

// Errors returned to the HTTP layer.
var (
	ErrInvalidCredentials = errors.New("invalid username or password")
	ErrInvalidToken       = errors.New("invalid or expired token")
	ErrRateLimited        = errors.New("too many login attempts; try again shortly")
)

const (
	// AccessTTL is deliberately short; the UI refreshes silently.
	AccessTTL = 15 * time.Minute
	// RefreshTTL is rotated on every use.
	RefreshTTL = 30 * 24 * time.Hour

	loginLimit  = 10
	loginWindow = 5 * time.Minute
)

// Manager validates credentials and mints tokens.
type Manager struct {
	Username   string
	Password   string
	secret     []byte
	Store      *store.Store
	Now        func() time.Time
	AccessTTL  time.Duration
	RefreshTTL time.Duration

	mu       sync.Mutex
	attempts map[string]*attempt
}

type attempt struct {
	count int
	reset time.Time
}

// New builds a manager. The caller is responsible for the required envs.
func New(username, password, secret string, st *store.Store) *Manager {
	return &Manager{
		Username: username, Password: password,
		secret: []byte(secret), Store: st,
		Now:        func() time.Time { return time.Now().UTC() },
		AccessTTL:  AccessTTL,
		RefreshTTL: RefreshTTL,
		attempts:   map[string]*attempt{},
	}
}

func (m *Manager) now() time.Time {
	if m.Now != nil {
		return m.Now().UTC()
	}
	return time.Now().UTC()
}

// Claims is the access-token payload.
type Claims struct {
	Sub string `json:"sub"`
	Iat int64  `json:"iat"`
	Exp int64  `json:"exp"`
	Jti string `json:"jti"`
}

// SignedIn is the result of a successful login or refresh.
type SignedIn struct {
	AccessToken string    `json:"access_token"`
	ExpiresAt   time.Time `json:"expires_at"`
	Refresh     string    `json:"-"`
	Username    string    `json:"username"`
}

// Login checks credentials, then issues an access and a refresh token.
func (m *Manager) Login(ctx context.Context, username, password, ip string) (SignedIn, error) {
	if !m.allow(ip) {
		return SignedIn{}, ErrRateLimited
	}
	userOK := subtle.ConstantTimeCompare([]byte(username), []byte(m.Username)) == 1
	passOK := subtle.ConstantTimeCompare([]byte(password), []byte(m.Password)) == 1
	if !userOK || !passOK {
		m.fail(ip)
		return SignedIn{}, ErrInvalidCredentials
	}
	m.reset(ip)
	return m.issue(ctx)
}

// Refresh rotates a refresh token and returns a new access token.
func (m *Manager) Refresh(ctx context.Context, refresh string) (SignedIn, error) {
	if strings.TrimSpace(refresh) == "" {
		return SignedIn{}, ErrInvalidToken
	}
	ok, err := m.Store.ConsumeRefreshToken(ctx, hashToken(refresh))
	if err != nil {
		return SignedIn{}, err
	}
	if !ok {
		return SignedIn{}, ErrInvalidToken
	}
	return m.issue(ctx)
}

// Logout revokes the presented refresh token.
func (m *Manager) Logout(ctx context.Context, refresh string) {
	if strings.TrimSpace(refresh) == "" {
		return
	}
	_ = m.Store.RevokeRefreshToken(ctx, hashToken(refresh))
}

func (m *Manager) issue(ctx context.Context) (SignedIn, error) {
	now := m.now()
	expires := now.Add(m.AccessTTL)
	claims := Claims{Sub: m.Username, Iat: now.Unix(), Exp: expires.Unix(), Jti: randomHex(12)}
	access, err := m.sign(claims)
	if err != nil {
		return SignedIn{}, err
	}
	refresh := randomHex(32)
	if err := m.Store.StoreRefreshToken(ctx, hashToken(refresh), m.Username, now.Add(m.RefreshTTL)); err != nil {
		return SignedIn{}, err
	}
	m.Store.PurgeExpiredRefreshTokens(ctx)
	return SignedIn{AccessToken: access, ExpiresAt: expires, Refresh: refresh, Username: m.Username}, nil
}

// Verify parses and validates an access token.
func (m *Manager) Verify(token string) (Claims, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return Claims{}, ErrInvalidToken
	}
	headerRaw, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return Claims{}, ErrInvalidToken
	}
	var header struct {
		Alg string `json:"alg"`
		Typ string `json:"typ"`
	}
	if json.Unmarshal(headerRaw, &header) != nil || header.Alg != "HS256" {
		return Claims{}, ErrInvalidToken
	}
	mac := hmac.New(sha256.New, m.secret)
	mac.Write([]byte(parts[0] + "." + parts[1]))
	expected := mac.Sum(nil)
	given, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil || !hmac.Equal(expected, given) {
		return Claims{}, ErrInvalidToken
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return Claims{}, ErrInvalidToken
	}
	var claims Claims
	if json.Unmarshal(payload, &claims) != nil {
		return Claims{}, ErrInvalidToken
	}
	if claims.Sub != m.Username || claims.Exp <= m.now().Unix() {
		return Claims{}, ErrInvalidToken
	}
	return claims, nil
}

func (m *Manager) sign(claims Claims) (string, error) {
	header, _ := json.Marshal(map[string]string{"alg": "HS256", "typ": "JWT"})
	payload, err := json.Marshal(claims)
	if err != nil {
		return "", err
	}
	signingInput := base64.RawURLEncoding.EncodeToString(header) + "." + base64.RawURLEncoding.EncodeToString(payload)
	mac := hmac.New(sha256.New, m.secret)
	mac.Write([]byte(signingInput))
	return signingInput + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil)), nil
}

// ---------------------------------------------------------- rate limiting

func (m *Manager) allow(ip string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	a, ok := m.attempts[ip]
	if !ok || m.now().After(a.reset) {
		return true
	}
	return a.count < loginLimit
}

func (m *Manager) fail(ip string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	a, ok := m.attempts[ip]
	if !ok || m.now().After(a.reset) {
		m.attempts[ip] = &attempt{count: 1, reset: m.now().Add(loginWindow)}
		return
	}
	a.count++
}

func (m *Manager) reset(ip string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.attempts, ip)
}

// --------------------------------------------------------------- helpers

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func randomHex(n int) string {
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		// crypto/rand failing is unrecoverable; never return a predictable token.
		panic("auth: crypto/rand: " + err.Error())
	}
	return hex.EncodeToString(buf)
}
