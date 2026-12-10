package backtest

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/Fatih918/crypto-tools/internal/jobs"
	"github.com/Fatih918/crypto-tools/internal/platform/database"
)

func TestStartFinalizationRejectsMissingDependencies(t *testing.T) {
	service, err := NewStartFinalizationServiceWithRepositories(nil, nil, nil)
	if err == nil || service != nil {
		t.Fatalf("constructor = (%v, %v), want error and nil service", service, err)
	}
}

const startFinalizationIntegrationLockID int64 = 0x4349505354415254

func TestStartFinalizationPostgresRequiresActiveWorkerLease(t *testing.T) {
	databaseURL := os.Getenv("CIP_TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("CIP_TEST_DATABASE_URL is not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	pool, err := database.Open(ctx, database.PoolConfig{
		URL: databaseURL, MaxConns: 6, MinConns: 0, HealthTimeout: 5 * time.Second,
	})
	if err != nil {
		t.Fatalf("open integration database: %v", err)
	}
	defer pool.Close()

	conn, err := pool.Acquire(ctx)
	if err != nil {
		t.Fatalf("acquire integration lock connection: %v", err)
	}
	if _, err := conn.Exec(ctx, "SELECT pg_advisory_lock($1)", startFinalizationIntegrationLockID); err != nil {
		conn.Release()
		t.Fatalf("acquire integration test lock: %v", err)
	}
	defer func() {
		unlockCtx, unlockCancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer unlockCancel()
		_, _ = conn.Exec(unlockCtx, "SELECT pg_advisory_unlock($1)", startFinalizationIntegrationLockID)
		conn.Release()
	}()
	if err := database.ApplyMigrations(ctx, pool); err != nil {
		t.Fatalf("apply migrations: %v", err)
	}
	if _, err := pool.Exec(ctx, "TRUNCATE TABLE cip.compute_jobs"); err != nil {
		t.Fatalf("reset compute queue: %v", err)
	}

	submissionService, err := NewSubmissionService(pool, jobs.DefaultMaxPendingJobs)
	if err != nil {
		t.Fatalf("create submission service: %v", err)
	}
	runRepository, err := database.NewBacktestRunRepository(pool)
	if err != nil {
		t.Fatalf("create run repository: %v", err)
	}
	jobRepository, err := jobs.NewRepository(pool)
	if err != nil {
		t.Fatalf("create job repository: %v", err)
	}
	finalizer, err := NewStartFinalizationService(pool)
	if err != nil {
		t.Fatalf("create start finalizer: %v", err)
	}

	workerID := "m13-7-3-4-1-integration-worker"
	submitAndClaim := func(suffix string) (Submission, time.Time) {
		t.Helper()
		runID := "m13-7-3-4-1-" + suffix + "-" + time.Now().UTC().Format("20060102150405.000000000")
		manifest := submissionManifest(t, runID)
		submission, submitErr := submissionService.Submit(ctx, SubmissionRequest{
			Manifest: manifest, CorrelationID: "4c0b8b3d-2f8a-4f1a-9c2b-5a6d8e7f9012",
		})
		if submitErr != nil {
			t.Fatalf("submit run: %v", submitErr)
		}
		claimed, claimErr := jobRepository.Claim(ctx, jobs.ClaimOptions{
			WorkerID: workerID, LeaseDuration: 30 * time.Second,
		})
		if claimErr != nil {
			t.Fatalf("claim backtest job: %v", claimErr)
		}
		if claimed.ID != submission.JobID {
			t.Fatalf("claimed job ID = %q, want %q", claimed.ID, submission.JobID)
		}
		return submission, manifest.CreatedAt.UTC().Truncate(time.Microsecond).Add(time.Microsecond)
	}

	valid, startedAt := submitAndClaim("valid")
	if err := finalizer.Finalize(ctx, StartFinalizationRequest{
		RunID: valid.RunID, JobID: valid.JobID, WorkerID: workerID, StartedAt: startedAt,
	}); err != nil {
		t.Fatalf("finalize valid run start: %v", err)
	}
	startedRun, err := runRepository.Get(ctx, valid.RunID)
	if err != nil {
		t.Fatalf("read started run: %v", err)
	}
	if startedRun.Status != "running" || startedRun.StartedAt == nil || !startedRun.StartedAt.Equal(startedAt) {
		t.Fatalf("unexpected started run: %+v", startedRun)
	}

	// A retryable queue failure keeps the run lifecycle running. The next
	// lease must be able to resume without appending a duplicate running event.
	if err := jobRepository.Fail(ctx, valid.JobID, workerID, jobs.JobError{
		Code: "TEMPORARY_TEST_FAILURE", Message: "retry the same backtest", Retryable: true,
	}, 0); err != nil {
		t.Fatalf("requeue backtest job for retry: %v", err)
	}
	reclaimed, err := jobRepository.Claim(ctx, jobs.ClaimOptions{
		WorkerID: workerID, LeaseDuration: 30 * time.Second,
	})
	if err != nil {
		t.Fatalf("reclaim backtest job: %v", err)
	}
	if reclaimed.ID != valid.JobID {
		t.Fatalf("reclaimed job ID = %q, want %q", reclaimed.ID, valid.JobID)
	}
	retryStartedAt := startedAt.Add(2 * time.Second)
	if err := finalizer.Finalize(ctx, StartFinalizationRequest{
		RunID: valid.RunID, JobID: valid.JobID, WorkerID: workerID, StartedAt: retryStartedAt,
	}); err != nil {
		t.Fatalf("finalize retry start: %v", err)
	}
	retriedRun, err := runRepository.Get(ctx, valid.RunID)
	if err != nil {
		t.Fatalf("read run after retry start: %v", err)
	}
	if retriedRun.Status != "running" || retriedRun.StartedAt == nil || !retriedRun.StartedAt.Equal(startedAt) {
		t.Fatalf("retry must preserve the original running event: %+v", retriedRun)
	}

	expired, expiredAt := submitAndClaim("expired")
	if _, err := pool.Exec(ctx,
		"UPDATE cip.compute_jobs SET lease_expires_at=NOW()-INTERVAL '1 second' WHERE id=$1", expired.JobID); err != nil {
		t.Fatalf("expire worker lease: %v", err)
	}
	err = finalizer.Finalize(ctx, StartFinalizationRequest{
		RunID: expired.RunID, JobID: expired.JobID, WorkerID: workerID, StartedAt: expiredAt,
	})
	if !errors.Is(err, jobs.ErrLeaseLost) {
		t.Fatalf("start finalization error = %v, want ErrLeaseLost", err)
	}
	unchangedRun, err := runRepository.Get(ctx, expired.RunID)
	if err != nil {
		t.Fatalf("read run after rejected start: %v", err)
	}
	if unchangedRun.Status != "queued" || unchangedRun.StartedAt != nil {
		t.Fatalf("stale lease changed run lifecycle: %+v", unchangedRun)
	}
}
