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

	cfg, err := loadWorkerConfig()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.WorkerID != "worker-test" || cfg.MetricsAddr != "127.0.0.1:9091" || cfg.LeaseDuration != 30*time.Second ||
		cfg.HeartbeatInterval != 10*time.Second || cfg.PollInterval != time.Second ||
		cfg.RetryDelay != 5*time.Second {
		t.Fatalf("unexpected worker config: %+v", cfg)
	}
	if cfg.PythonSourceDir != source {
		t.Fatalf("unexpected Python source directory: %s", cfg.PythonSourceDir)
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
