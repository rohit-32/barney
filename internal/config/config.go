package config

import (
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Bootstrap is process configuration. Everything else lives in the database
// and is editable from the dashboard.
type Bootstrap struct {
	DBPath   string
	BindAddr string
	Mode     string
}

func envOr(key, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(key)); value != "" {
		return value
	}
	return fallback
}

// Load reads and validates process configuration.
func Load() (Bootstrap, error) {
	cfg := Bootstrap{
		DBPath:   envOr("BARNEY_DB", "data/barney.db"),
		BindAddr: envOr("BIND_ADDR", "127.0.0.1:8080"),
		Mode:     envOr("MODE", "all"),
	}
	switch cfg.Mode {
	case "all", "api", "worker":
	default:
		return cfg, fmt.Errorf("MODE must be all, api or worker (got %q)", cfg.Mode)
	}
	if err := os.MkdirAll(filepath.Dir(cfg.DBPath), 0o700); err != nil {
		return cfg, fmt.Errorf("data dir: %w", err)
	}
	return cfg, nil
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
