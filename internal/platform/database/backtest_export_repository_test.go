package database

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Fatih918/crypto-tools/internal/backtest"
	exportdomain "github.com/Fatih918/crypto-tools/internal/backtest/export"
)

func TestBacktestExportRepositoryPostgresIntegration(t *testing.T) {
	databaseURL := os.Getenv("CIP_TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("CIP_TEST_DATABASE_URL is not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	pool, err := Open(ctx, PoolConfig{URL: databaseURL, MaxConns: 3, MinConns: 0, HealthTimeout: 5 * time.Second})
	if err != nil {
		t.Fatalf("open integration database: %v", err)
	}
	defer pool.Close()
	if err := ApplyMigrations(ctx, pool); err != nil {
		t.Fatalf("apply migrations: %v", err)
	}

	outer, err := pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin fixture transaction: %v", err)
	}
	defer outer.Rollback(ctx)

	manifest := integrationBacktestRunManifest(t)
	manifest.RunID = fmt.Sprintf("export-integration-%d", time.Now().UnixNano())
	runs, err := NewBacktestRunRepository(outer)
	if err != nil {
		t.Fatalf("create run repository: %v", err)
	}
	if err := runs.Create(ctx, manifest); err != nil {
		t.Fatalf("create run: %v", err)
	}
	started := manifest.CreatedAt.Add(time.Minute)
	finished := started.Add(time.Minute)
	if err := runs.AppendStatus(ctx, manifest.RunID, backtest.BacktestRunRunning, started); err != nil {
		t.Fatalf("start run: %v", err)
	}
	if err := runs.AppendStatus(ctx, manifest.RunID, backtest.BacktestRunSucceeded, finished); err != nil {
		t.Fatalf("succeed run: %v", err)
	}
	if _, err := outer.Exec(ctx, `INSERT INTO cip.backtest_run_results
		(run_id, result_schema_version, result_fingerprint, trading_cost_policy, carry_cost_policy)
		VALUES ($1, 1, $2, '{}'::jsonb, '{}'::jsonb)`, manifest.RunID, strings.Repeat("a", 64)); err != nil {
		t.Fatalf("insert result fixture: %v", err)
	}

	repository, err := NewBacktestExportRepository(outer)
	if err != nil {
		t.Fatalf("create export repository: %v", err)
	}
	createdAt := time.Now().UTC().Truncate(time.Microsecond)
	firstID := "a6c7d4f1-4f6e-4b82-9e1b-4f1d8c0a1234"
	first, created, err := repository.CreateQueuedInTx(ctx, outer, exportdomain.Metadata{
		ExportID: firstID, RunID: manifest.RunID, ExportSchemaVersion: 1,
		Status: exportdomain.StatusQueued, CreatedAt: createdAt, UpdatedAt: createdAt,
	})
	if err != nil {
		t.Fatalf("create export: %v", err)
	}
	if !created || first.ExportID != firstID || first.Status != exportdomain.StatusQueued {
		t.Fatalf("unexpected first export: created=%v metadata=%+v", created, first)
	}

	second, created, err := repository.CreateQueuedInTx(ctx, outer, exportdomain.Metadata{
		ExportID: "b6c7d4f1-4f6e-4b82-9e1b-4f1d8c0a1234", RunID: manifest.RunID,
		ExportSchemaVersion: 1, Status: exportdomain.StatusQueued, CreatedAt: createdAt.Add(time.Minute),
		UpdatedAt: createdAt.Add(time.Minute),
	})
	if err != nil {
		t.Fatalf("reuse export identity: %v", err)
	}
	if created || second.ExportID != firstID {
		t.Fatalf("idempotent create = (created=%v, id=%s), want existing %s", created, second.ExportID, firstID)
	}

	loaded, err := repository.Get(ctx, firstID)
	if err != nil {
		t.Fatalf("get export: %v", err)
	}
	if loaded.Status != exportdomain.StatusQueued || loaded.RunID != manifest.RunID || loaded.ExportSchemaVersion != 1 {
		t.Fatalf("unexpected loaded export: %+v", loaded)
	}
	var eventCount int
	if err := outer.QueryRow(ctx, "SELECT COUNT(*) FROM cip.backtest_export_events WHERE export_id=$1", firstID).Scan(&eventCount); err != nil {
		t.Fatalf("count export events: %v", err)
	}
	if eventCount != 1 {
		t.Fatalf("initial event count = %d, want 1", eventCount)
	}

	secondExportID := "c6c7d4f1-4f6e-4b82-9e1b-4f1d8c0a1234"
	secondExport, created, err := repository.CreateQueuedInTx(ctx, outer, exportdomain.Metadata{
		ExportID: secondExportID, RunID: manifest.RunID, ExportSchemaVersion: 2,
		Status: exportdomain.StatusQueued, CreatedAt: createdAt, UpdatedAt: createdAt,
	})
	if err != nil || !created {
		t.Fatalf("create lifecycle fixture: metadata=%+v created=%v err=%v", secondExport, created, err)
	}
	jobID := "d6c7d4f1-4f6e-4b82-9e1b-4f1d8c0a1234"
	workerID := "export-integration-worker"
	if _, err := outer.Exec(ctx, `INSERT INTO cip.compute_jobs
		(id, job_type, schema_version, payload, status, attempts, max_attempts, available_at,
		 lease_owner, lease_expires_at, correlation_id, created_at, updated_at, started_at)
		VALUES ($1, 'backtest.export.xlsx', 'cip.backtest.export.xlsx.v1',
		 jsonb_build_object('export_id',$2::text), 'running', 1, 3, NOW(), $3, NOW()+INTERVAL '5 minutes',
		 'e6c7d4f1-4f6e-4b82-9e1b-4f1d8c0a1234', NOW(), NOW(), NOW())`,
		jobID, secondExportID, workerID); err != nil {
		t.Fatalf("insert leased export job: %v", err)
	}
	startedAt := createdAt.Add(time.Minute)
	if err := repository.StartInTx(ctx, outer, secondExportID, jobID, workerID, startedAt); err != nil {
		t.Fatalf("start export under lease: %v", err)
	}
	availableAt := startedAt.Add(time.Minute)
	if err := repository.PublishAvailableInTx(ctx, outer, secondExportID, jobID, workerID,
		"a7c7d4f1-4f6e-4b82-9e1b-4f1d8c0a1234", strings.Repeat("b", 64), 4096, availableAt); err != nil {
		t.Fatalf("publish export under lease: %v", err)
	}
	published, err := repository.Get(ctx, secondExportID)
	if err != nil {
		t.Fatalf("get published export: %v", err)
	}
	if published.Status != exportdomain.StatusAvailable || published.ArtifactBytes != 4096 ||
		published.ArtifactSHA256 != strings.Repeat("b", 64) || published.AvailableAt == nil {
		t.Fatalf("unexpected published export metadata: %+v", published)
	}

	availableKeys, err := repository.ReadAvailableStorageKeys(ctx, 10)
	if err != nil {
		t.Fatalf("list available artifact references: %v", err)
	}
	foundStorageKey := false
	for _, key := range availableKeys {
		if key == "a7c7d4f1-4f6e-4b82-9e1b-4f1d8c0a1234" {
			foundStorageKey = true
			break
		}
	}
	if !foundStorageKey {
		t.Fatalf("available artifact keys = %v, want published storage key", availableKeys)
	}

	cancelExportID := "f6c7d4f1-4f6e-4b82-9e1b-4f1d8c0a1234"
	if _, created, err := repository.CreateQueuedInTx(ctx, outer, exportdomain.Metadata{
		ExportID: cancelExportID, RunID: manifest.RunID, ExportSchemaVersion: 3,
		Status: exportdomain.StatusQueued, CreatedAt: createdAt, UpdatedAt: createdAt,
	}); err != nil || !created {
		t.Fatalf("create cancellation fixture: created=%v err=%v", created, err)
	}
	cancelJobID := "a6c7d4f1-4f6e-4b82-9e1b-4f1d8c0a1234"
	if _, err := outer.Exec(ctx, `INSERT INTO cip.compute_jobs
		(id, job_type, schema_version, payload, status, attempts, max_attempts, available_at,
		 lease_owner, lease_expires_at, cancel_requested_at, correlation_id, created_at, updated_at, started_at)
		VALUES ($1, 'backtest.export.xlsx', 'cip.backtest.export.xlsx.v1',
		 jsonb_build_object('export_id',$2::text), 'running', 1, 3, NOW(), $3, NOW()+INTERVAL '5 minutes',
		 NOW(), 'b6c7d4f1-4f6e-4b82-9e1b-4f1d8c0a1234', NOW(), NOW(), NOW())`,
		cancelJobID, cancelExportID, workerID); err != nil {
		t.Fatalf("insert cancellation-requested export job: %v", err)
	}
	if err := repository.StartInTx(ctx, outer, cancelExportID, cancelJobID, workerID, startedAt); err != nil {
		t.Fatalf("start export before cooperative cancellation: %v", err)
	}
	if err := repository.PublishAvailableInTx(ctx, outer, cancelExportID, cancelJobID, workerID,
		"opaque/cancelled-export-key", strings.Repeat("c", 64), 1024, availableAt); !errors.Is(err, ErrBacktestExportCancellationRequested) {
		t.Fatalf("publish after cancellation request error = %v, want ErrBacktestExportCancellationRequested", err)
	}
}

func TestBacktestExportRepositoryRejectsMissingSource(t *testing.T) {
	if _, err := NewBacktestExportRepository(nil); err == nil {
		t.Fatal("constructor accepted nil database")
	}
}
