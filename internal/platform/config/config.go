package config

import (
	"fmt"
	"os"
	"strings"
	"time"
)

type Config struct {
	Environment     string
	HTTPAddr        string
	ShutdownTimeout time.Duration
	LogLevel        string
}

func Load() (Config, error) {
	cfg := Config{
		Environment:     env("CIP_ENV", "development"),
		HTTPAddr:        env("CIP_HTTP_ADDR", "127.0.0.1:8080"),
		ShutdownTimeout: 10 * time.Second,
		LogLevel:        strings.ToLower(env("CIP_LOG_LEVEL", "info")),
	}

	if raw := os.Getenv("CIP_SHUTDOWN_TIMEOUT"); raw != "" {
		d, err := time.ParseDuration(raw)
		if err != nil || d <= 0 {
			return Config{}, fmt.Errorf("CIP_SHUTDOWN_TIMEOUT must be a positive duration")
		}
		cfg.ShutdownTimeout = d
	}

	switch cfg.Environment {
	case "development", "test", "production":
	default:
		return Config{}, fmt.Errorf("CIP_ENV must be development, test, or production")
	}
	if strings.TrimSpace(cfg.HTTPAddr) == "" {
		return Config{}, fmt.Errorf("CIP_HTTP_ADDR must not be empty")
	}
	switch cfg.LogLevel {
	case "debug", "info", "warn", "error":
	default:
		return Config{}, fmt.Errorf("CIP_LOG_LEVEL must be debug, info, warn, or error")
	}
	return cfg, nil
}

func env(key, fallback string) string {
	value := strings.TrimSpace(os.Getenv(key))
	if value == "" {
		return fallback
	}
	return value
}
