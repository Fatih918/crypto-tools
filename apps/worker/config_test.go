package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestLoadWorkerConfigDefaults(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "src")
	if err := os.Mkdir(source, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CIP_PYTHON_WORKING_DIR", root)
	t.Setenv("CIP_WORKER_ID", "worker-test")
	t.Setenv("CIP_WORKER_LEASE_DURATION", "")
	t.Setenv("CIP_WORKER_HEARTBEAT_INTERVAL", "")
	t.Setenv("CIP_WORKER_POLL_INTERVAL", "")
	t.Setenv("CIP_WORKER_RETRY_DELAY", "")
	t.Setenv("CIP_BACKTEST_MAX_DATASET_CANDLES", "")
	t.Setenv("CIP_EXPORT_STAGING_DIR", "")
	t.Setenv("CIP_EXPORT_STORAGE_DIR", "")
	t.Setenv("CIP_EXPORT_MAX_ARTIFACT_BYTES", "")

	cfg, err := loadWorkerConfig()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.WorkerID != "worker-test" || cfg.MetricsAddr != "127.0.0.1:9091" || cfg.LeaseDuration != 30*time.Second ||
		cfg.HeartbeatInterval != 10*time.Second || cfg.PollInterval != time.Second ||
		cfg.RetryDelay != 5*time.Second || cfg.BacktestMaxDatasetCandles != 50000 {
		t.Fatalf("unexpected worker config: %+v", cfg)
	}
	if cfg.PythonSourceDir != source {
		t.Fatalf("unexpected Python source directory: %s", cfg.PythonSourceDir)
	}
	if cfg.ExportMaxArtifactBytes != 128*1024*1024 || !filepath.IsAbs(cfg.ExportStagingDir) || !filepath.IsAbs(cfg.ExportStorageDir) {
		t.Fatalf("unexpected export worker config: %+v", cfg)
	}
}

func TestLoadWorkerConfigRejectsHeartbeatOutsideLease(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CIP_PYTHON_WORKING_DIR", root)
	t.Setenv("CIP_WORKER_LEASE_DURATION", "10s")
	t.Setenv("CIP_WORKER_HEARTBEAT_INTERVAL", "5s")

	if _, err := loadWorkerConfig(); err == nil {
		t.Fatal("expected invalid heartbeat interval")
	}
}

func TestLoadWorkerConfigRejectsMissingPythonSource(t *testing.T) {
	t.Setenv("CIP_PYTHON_WORKING_DIR", filepath.Join(t.TempDir(), "missing"))
	if _, err := loadWorkerConfig(); err == nil {
		t.Fatal("expected missing Python source directory error")
	}
}

func TestLoadWorkerConfigAcceptsDatasetBudgetOverride(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CIP_PYTHON_WORKING_DIR", root)
	t.Setenv("CIP_BACKTEST_MAX_DATASET_CANDLES", "125000")

	cfg, err := loadWorkerConfig()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.BacktestMaxDatasetCandles != 125000 {
		t.Fatalf("dataset candle budget = %d, want 125000", cfg.BacktestMaxDatasetCandles)
	}
}

func TestLoadWorkerConfigRejectsInvalidDatasetBudget(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CIP_PYTHON_WORKING_DIR", root)
	for _, value := range []string{"0", "-1", "500001", "many"} {
		t.Run(value, func(t *testing.T) {
			t.Setenv("CIP_BACKTEST_MAX_DATASET_CANDLES", value)
			if _, err := loadWorkerConfig(); err == nil {
				t.Fatalf("expected invalid dataset budget %q to fail", value)
			}
		})
	}
}

func TestLoadWorkerConfigRejectsInvalidExportArtifactLimit(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CIP_PYTHON_WORKING_DIR", root)
	t.Setenv("CIP_EXPORT_MAX_ARTIFACT_BYTES", "0")
	if _, err := loadWorkerConfig(); err == nil {
		t.Fatal("expected invalid export artifact limit")
	}
}

func TestLoadWorkerConfigAcceptsExportDirectoriesAndLimit(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	staging := filepath.Join(root, "staging")
	storage := filepath.Join(root, "artifacts")
	t.Setenv("CIP_PYTHON_WORKING_DIR", root)
	t.Setenv("CIP_EXPORT_STAGING_DIR", staging)
	t.Setenv("CIP_EXPORT_STORAGE_DIR", storage)
	t.Setenv("CIP_EXPORT_MAX_ARTIFACT_BYTES", "67108864")
	cfg, err := loadWorkerConfig()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ExportStagingDir != staging || cfg.ExportStorageDir != storage || cfg.ExportMaxArtifactBytes != 67108864 {
		t.Fatalf("unexpected export settings: %+v", cfg)
	}
}
