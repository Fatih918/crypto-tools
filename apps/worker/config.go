package main

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	backtestapp "github.com/Fatih918/crypto-tools/internal/application/backtest"
)

type workerConfig struct {
	WorkerID                  string
	MetricsAddr               string
	PythonExecutable          string
	WorkingDir                string
	PythonSourceDir           string
	LeaseDuration             time.Duration
	HeartbeatInterval         time.Duration
	PollInterval              time.Duration
	RetryDelay                time.Duration
	BacktestMaxDatasetCandles int
	ExportStagingDir          string
	ExportStorageDir          string
	ExportMaxArtifactBytes    int64
}

func loadWorkerConfig() (workerConfig, error) {
	pythonDefault := "python3"
	if runtime.GOOS == "windows" {
		pythonDefault = "python"
	}
	executable := envValue("CIP_PYTHON_EXECUTABLE", pythonDefault)
	workingDir := envValue("CIP_PYTHON_WORKING_DIR", filepath.Join("workers", "python"))
	absoluteWorkingDir, err := filepath.Abs(workingDir)
	if err != nil {
		return workerConfig{}, fmt.Errorf("resolve Python working directory: %w", err)
	}
	pythonSourceDir := filepath.Join(absoluteWorkingDir, "src")
	if info, err := os.Stat(pythonSourceDir); err != nil || !info.IsDir() {
		return workerConfig{}, fmt.Errorf("Python source directory does not exist: %s", pythonSourceDir)
	}

	workerID := strings.TrimSpace(os.Getenv("CIP_WORKER_ID"))
	if workerID == "" {
		hostname, err := os.Hostname()
		if err != nil {
			hostname = "unknown-host"
		}
		workerID = fmt.Sprintf("%s-%d", hostname, os.Getpid())
	}

	cfg := workerConfig{
		WorkerID: workerID, MetricsAddr: envValue("CIP_WORKER_METRICS_ADDR", "127.0.0.1:9091"), PythonExecutable: executable,
		WorkingDir: absoluteWorkingDir, PythonSourceDir: pythonSourceDir,
		LeaseDuration: 30 * time.Second, HeartbeatInterval: 10 * time.Second,
		PollInterval: time.Second, RetryDelay: 5 * time.Second,
		BacktestMaxDatasetCandles: backtestapp.DefaultBacktestDatasetCandles,
		ExportStagingDir:          filepath.Join(os.TempDir(), "cip", "xlsx-staging"),
		ExportStorageDir:          filepath.Join("data", "exports"),
		ExportMaxArtifactBytes:    128 * 1024 * 1024,
	}
	durations := []struct {
		key      string
		target   *time.Duration
		fallback time.Duration
	}{
		{"CIP_WORKER_LEASE_DURATION", &cfg.LeaseDuration, cfg.LeaseDuration},
		{"CIP_WORKER_HEARTBEAT_INTERVAL", &cfg.HeartbeatInterval, cfg.HeartbeatInterval},
		{"CIP_WORKER_POLL_INTERVAL", &cfg.PollInterval, cfg.PollInterval},
		{"CIP_WORKER_RETRY_DELAY", &cfg.RetryDelay, cfg.RetryDelay},
	}
	for _, item := range durations {
		raw := strings.TrimSpace(os.Getenv(item.key))
		if raw == "" {
			continue
		}
		value, err := time.ParseDuration(raw)
		if err != nil || value < 0 || (value == 0 && item.key != "CIP_WORKER_RETRY_DELAY") {
			return workerConfig{}, fmt.Errorf("%s must be a valid positive duration", item.key)
		}
		*item.target = value
	}
	if raw := strings.TrimSpace(os.Getenv("CIP_EXPORT_STAGING_DIR")); raw != "" {
		cfg.ExportStagingDir = raw
	}
	if raw := strings.TrimSpace(os.Getenv("CIP_EXPORT_STORAGE_DIR")); raw != "" {
		cfg.ExportStorageDir = raw
	}
	if raw := strings.TrimSpace(os.Getenv("CIP_EXPORT_MAX_ARTIFACT_BYTES")); raw != "" {
		value, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || value < 1 {
			return workerConfig{}, fmt.Errorf("CIP_EXPORT_MAX_ARTIFACT_BYTES must be a positive integer")
		}
		cfg.ExportMaxArtifactBytes = value
	}
	cfg.ExportStagingDir, err = filepath.Abs(cfg.ExportStagingDir)
	if err != nil {
		return workerConfig{}, fmt.Errorf("resolve export staging directory: %w", err)
	}
	cfg.ExportStorageDir, err = filepath.Abs(cfg.ExportStorageDir)
	if err != nil {
		return workerConfig{}, fmt.Errorf("resolve export storage directory: %w", err)
	}

	if raw := strings.TrimSpace(os.Getenv("CIP_BACKTEST_MAX_DATASET_CANDLES")); raw != "" {
		value, err := strconv.Atoi(raw)
		if err != nil || value < 1 || value > backtestapp.MaxBacktestDatasetCandles {
			return workerConfig{}, fmt.Errorf("CIP_BACKTEST_MAX_DATASET_CANDLES must be an integer between 1 and %d", backtestapp.MaxBacktestDatasetCandles)
		}
		cfg.BacktestMaxDatasetCandles = value
	}
	if cfg.LeaseDuration < 3*time.Second || cfg.LeaseDuration > 24*time.Hour {
		return workerConfig{}, fmt.Errorf("CIP_WORKER_LEASE_DURATION must be between 3s and 24h")
	}
	if cfg.HeartbeatInterval*2 >= cfg.LeaseDuration {
		return workerConfig{}, fmt.Errorf("CIP_WORKER_HEARTBEAT_INTERVAL must be less than half the lease duration")
	}
	return cfg, nil
}

func envValue(key, fallback string) string {
	value := strings.TrimSpace(os.Getenv(key))
	if value == "" {
		return fallback
	}
	return value
}
