package config

import (
	"os"
	"path/filepath"
	"testing"
)

func unsetEnvForTest(t *testing.T, keys ...string) {
	t.Helper()
	for _, key := range keys {
		value, existed := os.LookupEnv(key)
		if err := os.Unsetenv(key); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if existed {
				_ = os.Setenv(key, value)
			} else {
				_ = os.Unsetenv(key)
			}
		})
	}
}

func TestLoadReadsDotEnvWithoutOverridingProcessEnvironment(t *testing.T) {
	t.Chdir(t.TempDir())
	unsetEnvForTest(t,
		"CIP_ENV", "CIP_HTTP_ADDR", "CIP_SHUTDOWN_TIMEOUT", "CIP_LOG_LEVEL",
		"CIP_DATABASE_URL", "CIP_DATABASE_MAX_CONNS", "CIP_DATABASE_MIN_CONNS",
		"CIP_DATABASE_HEALTH_TIMEOUT",
	)
	content := "# local development settings\n" +
		"CIP_ENV=development\n" +
		"CIP_HTTP_ADDR=127.0.0.1:18080\n" +
		"CIP_LOG_LEVEL='debug'\n" +
		"CIP_DATABASE_MAX_CONNS=8\n"
	if err := os.WriteFile(filepath.Join(".", ".env"), []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CIP_HTTP_ADDR", "127.0.0.1:19090")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.HTTPAddr != "127.0.0.1:19090" {
		t.Fatalf("process environment should take precedence, got %q", cfg.HTTPAddr)
	}
	if cfg.LogLevel != "debug" || cfg.DatabaseMaxConns != 8 {
		t.Fatalf("expected values from .env, got %+v", cfg)
	}
}

func TestLoadDotEnvMissingFileIsAllowed(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := loadDotEnv(".env"); err != nil {
		t.Fatalf("loadDotEnv() error = %v", err)
	}
}

func TestLoadDotEnvRejectsMalformedLine(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.WriteFile(".env", []byte("not-an-assignment\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := loadDotEnv(".env"); err == nil {
		t.Fatal("loadDotEnv() expected malformed-line error")
	}
}

func TestParseDotEnvValue(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  string
	}{
		{name: "plain", input: "value", want: "value"},
		{name: "inline comment", input: "value # comment", want: "value"},
		{name: "single quoted", input: "'value with spaces'", want: "value with spaces"},
		{name: "double quoted", input: "\"value\\nnext\"", want: "value\nnext"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseDotEnvValue(tt.input)
			if err != nil {
				t.Fatalf("parseDotEnvValue() error = %v", err)
			}
			if got != tt.want {
				t.Fatalf("parseDotEnvValue() = %q, want %q", got, tt.want)
			}
		})
	}
}
