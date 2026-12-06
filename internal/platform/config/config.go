package config

import (
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	Environment           string
	HTTPAddr              string
	ShutdownTimeout       time.Duration
	LogLevel              string
	DatabaseURL           string
	DatabaseMaxConns      int32
	DatabaseMinConns      int32
	DatabaseHealthTimeout time.Duration
}

func Load() (Config, error) {
	if err := loadDotEnv(".env"); err != nil {
		return Config{}, fmt.Errorf("load .env: %w", err)
	}

	cfg := Config{
		Environment:           env("CIP_ENV", "development"),
		HTTPAddr:              env("CIP_HTTP_ADDR", "127.0.0.1:8080"),
		ShutdownTimeout:       10 * time.Second,
		LogLevel:              strings.ToLower(env("CIP_LOG_LEVEL", "info")),
		DatabaseURL:           strings.TrimSpace(os.Getenv("CIP_DATABASE_URL")),
		DatabaseMaxConns:      10,
		DatabaseMinConns:      1,
		DatabaseHealthTimeout: 3 * time.Second,
	}

	if raw := os.Getenv("CIP_SHUTDOWN_TIMEOUT"); raw != "" {
		d, err := time.ParseDuration(raw)
		if err != nil || d <= 0 {
			return Config{}, fmt.Errorf("CIP_SHUTDOWN_TIMEOUT must be a positive duration")
		}
		cfg.ShutdownTimeout = d
	}
	if raw := os.Getenv("CIP_DATABASE_MAX_CONNS"); raw != "" {
		value, err := strconv.ParseInt(raw, 10, 32)
		if err != nil || value < 1 {
			return Config{}, fmt.Errorf("CIP_DATABASE_MAX_CONNS must be a positive integer")
		}
		cfg.DatabaseMaxConns = int32(value)
	}
	if raw := os.Getenv("CIP_DATABASE_MIN_CONNS"); raw != "" {
		value, err := strconv.ParseInt(raw, 10, 32)
		if err != nil || value < 1 {
			return Config{}, fmt.Errorf("CIP_DATABASE_MIN_CONNS must be a positive integer")
		}
		cfg.DatabaseMinConns = int32(value)
	}
	if raw := os.Getenv("CIP_DATABASE_HEALTH_TIMEOUT"); raw != "" {
		d, err := time.ParseDuration(raw)
		if err != nil || d <= 0 {
			return Config{}, fmt.Errorf("CIP_DATABASE_HEALTH_TIMEOUT must be a positive duration")
		}
		cfg.DatabaseHealthTimeout = d
	}
	if cfg.DatabaseMinConns > cfg.DatabaseMaxConns {
		return Config{}, fmt.Errorf("CIP_DATABASE_MIN_CONNS must not exceed CIP_DATABASE_MAX_CONNS")
	}
	if cfg.DatabaseURL != "" {
		parsed, err := url.ParseRequestURI(cfg.DatabaseURL)
		if err != nil || (parsed.Scheme != "postgres" && parsed.Scheme != "postgresql") || parsed.Host == "" {
			return Config{}, fmt.Errorf("CIP_DATABASE_URL must be a valid PostgreSQL URL")
		}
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
