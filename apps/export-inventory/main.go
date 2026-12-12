package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	exportapp "github.com/Fatih918/crypto-tools/internal/application/export"
	"github.com/Fatih918/crypto-tools/internal/platform/config"
	"github.com/Fatih918/crypto-tools/internal/platform/database"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "export-inventory:", err)
		os.Exit(1)
	}
}

func run() error {
	storageDir := flag.String("storage-dir", os.Getenv("CIP_EXPORT_STORAGE_DIR"), "existing XLSX artifact storage directory")
	stagingDir := flag.String("staging-dir", os.Getenv("CIP_EXPORT_STAGING_DIR"), "existing XLSX worker staging directory")
	maxEntries := flag.Int("max-entries", 10000, "maximum combined database references and filesystem entries")
	maxDuration := flag.Duration("max-duration", 10*time.Second, "maximum inventory duration")
	gracePeriod := flag.Duration("grace-period", 24*time.Hour, "minimum age for temporary and staging candidates")
	flag.Parse()
	if *storageDir == "" || *stagingDir == "" {
		return errors.New("--storage-dir and --staging-dir (or CIP_EXPORT_STORAGE_DIR/CIP_EXPORT_STAGING_DIR) are required")
	}
	platformConfig, err := config.Load()
	if err != nil {
		return err
	}
	if platformConfig.DatabaseURL == "" {
		return errors.New("CIP_DATABASE_URL is required")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	pool, err := database.Open(ctx, database.PoolConfig{
		URL: platformConfig.DatabaseURL, MaxConns: 2, MinConns: 0,
		HealthTimeout: platformConfig.DatabaseHealthTimeout,
	})
	if err != nil {
		return fmt.Errorf("connect to database: %w", err)
	}
	defer pool.Close()
	repository, err := database.NewBacktestExportRepository(pool)
	if err != nil {
		return err
	}
	inventory, err := exportapp.NewArtifactInventory(repository, exportapp.InventoryConfig{
		StorageDir: *storageDir, StagingDir: *stagingDir, MaxEntries: *maxEntries,
		MaxDuration: *maxDuration, GracePeriod: *gracePeriod,
	})
	if err != nil {
		return err
	}
	result, scanErr := inventory.Run(ctx)
	if err := json.NewEncoder(os.Stdout).Encode(result); err != nil {
		return fmt.Errorf("encode inventory result: %w", err)
	}
	if scanErr != nil {
		return scanErr
	}
	return nil
}
