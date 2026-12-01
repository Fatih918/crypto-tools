package config

import (
	"testing"
	"time"
)

func clearDatabaseEnv(t *testing.T) {
	t.Helper()
	for _, key := range []string{
		"CIP_DATABASE_URL",
		"CIP_DATABASE_MAX_CONNS",
		"CIP_DATABASE_MIN_CONNS",
		"CIP_DATABASE_HEALTH_TIMEOUT",
	} {
		t.Setenv(key, "")
	}
}

func TestLoadDefaults(t *testing.T) {
	clearDatabaseEnv(t)
	t.Setenv("CIP_ENV", "")
	t.Setenv("CIP_HTTP_ADDR", "")
	t.Setenv("CIP_SHUTDOWN_TIMEOUT", "")
	t.Setenv("CIP_LOG_LEVEL", "")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.Environment != "development" || cfg.HTTPAddr != "127.0.0.1:8080" {
		t.Fatalf("unexpected defaults: %+v", cfg)
	}
	if cfg.ShutdownTimeout != 10*time.Second || cfg.LogLevel != "info" {
		t.Fatalf("unexpected defaults: %+v", cfg)
	}
	if cfg.DatabaseURL != "" || cfg.DatabaseMaxConns != 10 || cfg.DatabaseMinConns != 1 ||
		cfg.DatabaseHealthTimeout != 3*time.Second {
		t.Fatalf("unexpected database defaults: %+v", cfg)
	}
}

func TestLoadOverrides(t *testing.T) {
	clearDatabaseEnv(t)
	t.Setenv("CIP_ENV", "production")
	t.Setenv("CIP_HTTP_ADDR", "0.0.0.0:9090")
	t.Setenv("CIP_SHUTDOWN_TIMEOUT", "5s")
	t.Setenv("CIP_LOG_LEVEL", "debug")
	t.Setenv("CIP_DATABASE_URL", "postgres://cip:secret@localhost:5432/cip")
	t.Setenv("CIP_DATABASE_MAX_CONNS", "8")
	t.Setenv("CIP_DATABASE_MIN_CONNS", "2")
	t.Setenv("CIP_DATABASE_HEALTH_TIMEOUT", "4s")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.Environment != "production" || cfg.HTTPAddr != "0.0.0.0:9090" ||
		cfg.ShutdownTimeout != 5*time.Second || cfg.LogLevel != "debug" {
		t.Fatalf("unexpected config: %+v", cfg)
	}
	if cfg.DatabaseURL == "" || cfg.DatabaseMaxConns != 8 || cfg.DatabaseMinConns != 2 ||
		cfg.DatabaseHealthTimeout != 4*time.Second {
		t.Fatalf("unexpected database config: %+v", cfg)
	}
}

func TestLoadRejectsInvalidValues(t *testing.T) {
	tests := []struct {
		name  string
		key   string
		value string
	}{
		{"environment", "CIP_ENV", "staging"},
		{"timeout", "CIP_SHUTDOWN_TIMEOUT", "0s"},
		{"log level", "CIP_LOG_LEVEL", "verbose"},
		{"database URL", "CIP_DATABASE_URL", "http://localhost/database"},
		{"database max connections", "CIP_DATABASE_MAX_CONNS", "0"},
		{"database min connections zero", "CIP_DATABASE_MIN_CONNS", "0"},
		{"database min connections negative", "CIP_DATABASE_MIN_CONNS", "-1"},
		{"database health timeout", "CIP_DATABASE_HEALTH_TIMEOUT", "0s"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			clearDatabaseEnv(t)
			t.Setenv("CIP_ENV", "development")
			t.Setenv("CIP_SHUTDOWN_TIMEOUT", "")
			t.Setenv("CIP_LOG_LEVEL", "info")
			t.Setenv(tt.key, tt.value)
			if _, err := Load(); err == nil {
				t.Fatal("Load() expected validation error")
			}
		})
	}
}

func TestLoadRejectsMinConnectionsAboveMax(t *testing.T) {
	clearDatabaseEnv(t)
	t.Setenv("CIP_DATABASE_MAX_CONNS", "2")
	t.Setenv("CIP_DATABASE_MIN_CONNS", "3")
	if _, err := Load(); err == nil {
		t.Fatal("Load() expected pool bounds validation error")
	}
}
