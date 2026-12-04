package config

import (
	"fmt"
	"os"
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
	return cfg, nil
}
