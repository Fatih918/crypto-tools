package main

import (
	"context"
	"fmt"
	"os"

	"github.com/Fatih918/crypto-tools/internal/platform/config"
	"github.com/Fatih918/crypto-tools/internal/platform/database"
)

func main() {
	if err := run(); err != nil {
		_, _ = fmt.Fprintln(os.Stderr, "migrate:", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	if cfg.DatabaseURL == "" {
		return fmt.Errorf("CIP_DATABASE_URL is required")
	}

	pool, err := database.Open(context.Background(), database.PoolConfig{
		URL:           cfg.DatabaseURL,
		MaxConns:      cfg.DatabaseMaxConns,
		MinConns:      cfg.DatabaseMinConns,
		HealthTimeout: cfg.DatabaseHealthTimeout,
	})
	if err != nil {
		return fmt.Errorf("connect to database: %w", err)
	}
	defer pool.Close()

	if err := database.ApplyMigrations(context.Background(), pool); err != nil {
		return err
	}
	fmt.Println("database migrations are up to date")
	return nil
}
