package config

import (
	"bufio"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
)

// Bootstrap is process configuration. Everything else lives in the database
// and is editable from the dashboard.
type Bootstrap struct {
	DBPath    string
	BindAddr  string
	Mode      string
	AdminUser string
	AdminPass string
	JWTSecret string
}

func envOr(key, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(key)); value != "" {
		return value
	}
	return fallback
}

// firstEnv returns the first non-empty value, preserving password whitespace.
func firstEnv(keys ...string) string {
	for _, key := range keys {
		if value := os.Getenv(key); value != "" {
			return value
		}
	}
	return ""
}

// Load reads and validates process configuration. A .env file next to the
// binary (or BARNEY_ENV_FILE) fills variables that are not already set in the
// real environment.
func Load() (Bootstrap, error) {
	loadDotEnv()
	host := envOr("BIND_HOST", "127.0.0.1")
	port := envOr("PORT", "8181")
	cfg := Bootstrap{
		DBPath: envOr("BARNEY_DB", "data/barney.db"),
		// BIND_ADDR wins when set, so an existing deployment keeps working.
		BindAddr: envOr("BIND_ADDR", net.JoinHostPort(host, port)),
		Mode:     envOr("MODE", "all"),
		// BARNEY_* names avoid collisions with unrelated ADMIN_* variables that
		// hosting shells often export. The short names stay as a fallback.
		AdminUser: firstEnv("BARNEY_ADMIN_USERNAME", "ADMIN_USERNAME"),
		AdminPass: firstEnv("BARNEY_ADMIN_PASSWORD", "ADMIN_PASSWORD"),
		JWTSecret: firstEnv("BARNEY_JWT_SECRET", "JWT_SECRET"),
	}
	switch cfg.Mode {
	case "all", "api", "worker":
	default:
		return cfg, fmt.Errorf("MODE must be all, api or worker (got %q)", cfg.Mode)
	}
	// Auth is mandatory: without these there is no way to protect the admin
	// API, so refuse to boot instead of falling open.
	var missing []string
	if strings.TrimSpace(cfg.AdminUser) == "" {
		missing = append(missing, "BARNEY_ADMIN_USERNAME")
	}
	if cfg.AdminPass == "" {
		missing = append(missing, "BARNEY_ADMIN_PASSWORD")
	}
	if cfg.JWTSecret == "" {
		missing = append(missing, "BARNEY_JWT_SECRET")
	}
	if len(missing) > 0 {
		return cfg, fmt.Errorf("missing required environment: %s", strings.Join(missing, ", "))
	}
	if len(cfg.JWTSecret) < 32 {
		return cfg, fmt.Errorf("JWT_SECRET must be at least 32 bytes (got %d)", len(cfg.JWTSecret))
	}
	if err := os.MkdirAll(filepath.Dir(cfg.DBPath), 0o700); err != nil {
		return cfg, fmt.Errorf("data dir: %w", err)
	}
	return cfg, nil
}

// loadDotEnv reads KEY=VALUE lines from .env (or BARNEY_ENV_FILE) and sets only
// the variables that are absent, so the real environment always wins.
func loadDotEnv() {
	path := strings.TrimSpace(os.Getenv("BARNEY_ENV_FILE"))
	if path == "" {
		path = ".env"
	}
	file, err := os.Open(path)
	if err != nil {
		return
	}
	defer file.Close()
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimPrefix(line, "export ")
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		value = strings.TrimSpace(value)
		if len(value) >= 2 {
			if (value[0] == '"' && value[len(value)-1] == '"') || (value[0] == '\'' && value[len(value)-1] == '\'') {
				value = value[1 : len(value)-1]
			}
		}
		if key == "" || os.Getenv(key) != "" {
			continue
		}
		_ = os.Setenv(key, value)
	}
}

// MasterKey returns the 32-byte AES key. BARNEY_MASTER_KEY wins when set; a
// base64 32-byte value is used verbatim, any other value is hashed. Without the
// variable a key file next to the database is read or created (0600), so the
// binary boots with no configuration while secrets stay encrypted at rest.
func (b Bootstrap) MasterKey() ([]byte, error) {
	if raw := strings.TrimSpace(os.Getenv("BARNEY_MASTER_KEY")); raw != "" {
		if decoded, err := base64.StdEncoding.DecodeString(raw); err == nil && len(decoded) == 32 {
			return decoded, nil
		}
		sum := sha256.Sum256([]byte(raw))
		return sum[:], nil
	}
	path := filepath.Join(filepath.Dir(b.DBPath), "master.key")
	if data, err := os.ReadFile(path); err == nil {
		if decoded, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(data))); err == nil && len(decoded) == 32 {
			return decoded, nil
		}
	}
	key := make([]byte, 32)
	if _, err := cryptoRand(key); err != nil {
		return nil, err
	}
	encoded := base64.StdEncoding.EncodeToString(key)
	if err := os.WriteFile(path, []byte(encoded+"\n"), 0o600); err != nil {
		return nil, fmt.Errorf("write master key: %w", err)
	}
	return key, nil
}

// cryptoRand is a variable so tests can force the key-file path.
var cryptoRand = func(b []byte) (int, error) {
	// os.ReadFile on /dev/urandom is portable and avoids pulling math/rand into
	// the key path.
	f, err := os.Open("/dev/urandom")
	if err != nil {
		return 0, err
	}
	defer f.Close()
	return f.Read(b)
}
