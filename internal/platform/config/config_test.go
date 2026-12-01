package config

import (
	"testing"
	"time"
)

func TestLoadDefaults(t *testing.T) {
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
}

func TestLoadOverrides(t *testing.T) {
	t.Setenv("CIP_ENV", "production")
	t.Setenv("CIP_HTTP_ADDR", "0.0.0.0:9090")
	t.Setenv("CIP_SHUTDOWN_TIMEOUT", "5s")
	t.Setenv("CIP_LOG_LEVEL", "debug")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.Environment != "production" || cfg.HTTPAddr != "0.0.0.0:9090" ||
		cfg.ShutdownTimeout != 5*time.Second || cfg.LogLevel != "debug" {
		t.Fatalf("unexpected config: %+v", cfg)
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
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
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
