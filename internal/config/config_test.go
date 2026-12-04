package config

import (
	"os"
	"path/filepath"
	"testing"
)

func withEnv(t *testing.T, values map[string]string) {
	t.Helper()
	for key, value := range values {
		t.Setenv(key, value)
	}
}

func TestDefaultBindIsLoopback8181(t *testing.T) {
	withEnv(t, map[string]string{"BIND_ADDR": "", "BIND_HOST": "", "PORT": "", "BARNEY_ENV_FILE": filepath.Join(t.TempDir(), "missing.env")})
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.BindAddr != "127.0.0.1:8181" {
		t.Fatalf("want 127.0.0.1:8181, got %q", cfg.BindAddr)
	}
}

func TestHostAndPortCompose(t *testing.T) {
	withEnv(t, map[string]string{"BIND_ADDR": "", "BIND_HOST": "0.0.0.0", "PORT": "9000", "BARNEY_ENV_FILE": filepath.Join(t.TempDir(), "missing.env")})
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.BindAddr != "0.0.0.0:9000" {
		t.Fatalf("want 0.0.0.0:9000, got %q", cfg.BindAddr)
	}
}

func TestBindAddrWinsForCompatibility(t *testing.T) {
	withEnv(t, map[string]string{"BIND_ADDR": "127.0.0.1:7000", "BIND_HOST": "0.0.0.0", "PORT": "9000", "BARNEY_ENV_FILE": filepath.Join(t.TempDir(), "missing.env")})
	cfg, _ := Load()
	if cfg.BindAddr != "127.0.0.1:7000" {
		t.Fatalf("BIND_ADDR should win, got %q", cfg.BindAddr)
	}
}

func TestDotEnvFillsMissingValues(t *testing.T) {
	dir := t.TempDir()
	envFile := filepath.Join(dir, ".env")
	if err := os.WriteFile(envFile, []byte("# comment\nPORT=8282\nBIND_HOST=0.0.0.0\nexport MODE=api\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	withEnv(t, map[string]string{"BIND_ADDR": "", "BIND_HOST": "", "PORT": "", "MODE": "", "BARNEY_ENV_FILE": envFile})
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.BindAddr != "0.0.0.0:8282" || cfg.Mode != "api" {
		t.Fatalf("dotenv not applied: %+v", cfg)
	}
}
