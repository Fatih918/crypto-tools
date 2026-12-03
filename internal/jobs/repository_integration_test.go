package jobs

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Fatih918/crypto-tools/internal/platform/database"
)

const integrationLockID int64 = 0x43495054455354

func integrationRepository(t *testing.T) (*Repository, context.Context) {
	t.Helper()

	databaseURL := os.Getenv("CIP_TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("CIP_TEST_DATABASE_URL is not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)

	pool, err := database.Open(ctx, database.PoolConfig{
		URL: databaseURL, MaxConns: 5, MinConns: 0, HealthTimeout: 5 * time.Second,
	})
	if err != nil {
		t.Fatalf("open integration database: %v", err)
	}
	t.Cleanup(pool.Close)

	// Serialize schema-resetting integration tests across Go packages.
	conn, err := pool.Acquire(ctx)
	if err != nil {
		t.Fatalf("acquire integration lock connection: %v", err)
	}
	if _, err := conn.Exec(ctx, "SELECT pg_advisory_lock($1)", integrationLockID); err != nil {
		conn.Release()
		t.Fatalf("acquire integration test lock: %v", err)
	}
	t.Cleanup(func() {
		unlockCtx, unlockCancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer unlockCancel()
		_, _ = conn.Exec(unlockCtx, "SELECT pg_advisory_unlock($1)", integrationLockID)
		conn.Release()
	})

	if err := database.ApplyMigrations(ctx, pool); err != nil {
		t.Fatalf("apply migrations: %v", err)
	}
	repository, err := NewRepository(pool)
	if err != nil {
		t.Fatalf("create jobs repository: %v", err)
	}
	return repository, ctx
}

func TestJobLifecyclePostgresIntegration(t *testing.T) {
	repository, ctx := integrationRepository(t)
	correlationID := "4c0b8b3d-2f8a-4f1a-9c2b-5a6d8e7f9012"

	queued, err := repository.Enqueue(ctx, EnqueueRequest{
		JobType: "test.lifecycle", SchemaVersion: "cip.job.v1",
		Payload: map[string]any{"value": 7}, CorrelationID: correlationID,
		IdempotencyKey: "lifecycle-test", MaxAttempts: 3,
	})
	if err != nil {
		t.Fatalf("enqueue job: %v", err)
	}
	duplicate, err := repository.Enqueue(ctx, EnqueueRequest{
		JobType: "test.lifecycle", SchemaVersion: "cip.job.v1",
		Payload: map[string]any{"value": 7}, CorrelationID: correlationID,
		IdempotencyKey: "lifecycle-test", MaxAttempts: 3,
	})
	if err != nil {
		t.Fatalf("enqueue idempotent duplicate: %v", err)
	}
	if duplicate.ID != queued.ID {
		t.Fatalf("idempotent enqueue returned %s, want %s", duplicate.ID, queued.ID)
	}

	first, err := repository.Claim(ctx, ClaimOptions{WorkerID: "worker-a", LeaseDuration: 30 * time.Second})
	if err != nil {
		t.Fatalf("claim job: %v", err)
	}
	if first.ID != queued.ID || first.Attempts != 1 || first.Status != "running" {
		t.Fatalf("unexpected claimed job: %+v", first)
	}
	cancelRequested, err := repository.Heartbeat(ctx, first.ID, "worker-a", 30*time.Second)
	if err != nil || cancelRequested {
		t.Fatalf("heartbeat = (%v, %v), want (false, nil)", cancelRequested, err)
	}

	if err := repository.Fail(ctx, first.ID, "worker-a", JobError{
		Code: "TEMPORARY", Message: "temporary provider outage", Retryable: true,
	}, 0); err != nil {
		t.Fatalf("schedule retry: %v", err)
	}

	second, err := repository.Claim(ctx, ClaimOptions{WorkerID: "worker-b", LeaseDuration: 30 * time.Second})
	if err != nil {
		t.Fatalf("claim retry: %v", err)
	}
	if second.ID != first.ID || second.Attempts != 2 {
		t.Fatalf("retry claim = %+v", second)
	}
	result := map[string]any{"computed": true}
	if err := repository.Complete(ctx, second.ID, "worker-b", result); err != nil {
		t.Fatalf("complete job: %v", err)
	}
	completed, err := repository.Get(ctx, queued.ID)
	if err != nil {
		t.Fatalf("get completed job: %v", err)
	}
	if completed.Status != "succeeded" || completed.Result["computed"] != true || completed.Attempts != 2 {
		t.Fatalf("unexpected completed job: %+v", completed)
	}
	if err := repository.Complete(ctx, second.ID, "worker-b", result); err != nil {
		t.Fatalf("idempotent duplicate completion: %v", err)
	}
	if err := repository.Complete(ctx, second.ID, "worker-b", map[string]any{}); !errors.Is(err, ErrResultConflict) {
		t.Fatalf("conflicting duplicate completion error = %v, want ErrResultConflict", err)
	}
}

func TestJobLeaseRecoveryAndCancellationPostgresIntegration(t *testing.T) {
	repository, ctx := integrationRepository(t)
	correlationID := "4c0b8b3d-2f8a-4f1a-9c2b-5a6d8e7f9012"

	job, err := repository.Enqueue(ctx, EnqueueRequest{
		JobType: "test.lease-recovery", SchemaVersion: "cip.job.v1",
		Payload: map[string]any{}, CorrelationID: correlationID, MaxAttempts: 2,
	})
	if err != nil {
		t.Fatalf("enqueue recovery job: %v", err)
	}
	first, err := repository.Claim(ctx, ClaimOptions{WorkerID: "worker-expired", LeaseDuration: time.Second})
	if err != nil {
		t.Fatalf("first claim: %v", err)
	}

	// Move the lease into the past deterministically instead of sleeping.
	_, err = repository.pool.Exec(ctx,
		"UPDATE cip.compute_jobs SET lease_expires_at=NOW()-INTERVAL '1 second' WHERE id=$1", job.ID)
	if err != nil {
		t.Fatalf("expire lease: %v", err)
	}
	second, err := repository.Claim(ctx, ClaimOptions{WorkerID: "worker-recovery", LeaseDuration: 30 * time.Second})
	if err != nil {
		t.Fatalf("reclaim expired job: %v", err)
	}
	if second.ID != first.ID || second.Attempts != 2 {
		t.Fatalf("reclaimed job = %+v", second)
	}
	if _, err := repository.Heartbeat(ctx, first.ID, "worker-expired", 30*time.Second); !errors.Is(err, ErrLeaseLost) {
		t.Fatalf("stale worker heartbeat error = %v, want ErrLeaseLost", err)
	}

	if err := repository.Cancel(ctx, second.ID); err != nil {
		t.Fatalf("request cancellation: %v", err)
	}
	requested, err := repository.Heartbeat(ctx, second.ID, "worker-recovery", 30*time.Second)
	if err != nil || !requested {
		t.Fatalf("cancellation heartbeat = (%v, %v), want (true, nil)", requested, err)
	}
	if err := repository.AcknowledgeCancellation(ctx, second.ID, "worker-recovery"); err != nil {
		t.Fatalf("acknowledge cancellation: %v", err)
	}
	cancelled, err := repository.Get(ctx, second.ID)
	if err != nil {
		t.Fatalf("get cancelled job: %v", err)
	}
	if cancelled.Status != "cancelled" || cancelled.CompletedAt == nil {
		t.Fatalf("unexpected cancelled job: %+v", cancelled)
	}
}

func TestQueuedJobCancellationPostgresIntegration(t *testing.T) {
	repository, ctx := integrationRepository(t)
	job, err := repository.Enqueue(ctx, EnqueueRequest{
		JobType: "test.queued-cancel", SchemaVersion: "cip.job.v1",
		Payload: map[string]any{}, CorrelationID: "4c0b8b3d-2f8a-4f1a-9c2b-5a6d8e7f9012",
	})
	if err != nil {
		t.Fatalf("enqueue job: %v", err)
	}
	if err := repository.Cancel(ctx, job.ID); err != nil {
		t.Fatalf("cancel queued job: %v", err)
	}
	cancelled, err := repository.Get(ctx, job.ID)
	if err != nil {
		t.Fatalf("get cancelled job: %v", err)
	}
	if cancelled.Status != "cancelled" {
		t.Fatalf("status = %q, want cancelled", cancelled.Status)
	}
	if _, err := repository.Claim(ctx, ClaimOptions{WorkerID: "worker", LeaseDuration: 30 * time.Second}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("claim after cancellation error = %v, want ErrNotFound", err)
	}
}

func TestExpiredLeaseFinalizesPendingCancellationPostgresIntegration(t *testing.T) {
	repository, ctx := integrationRepository(t)
	job, err := repository.Enqueue(ctx, EnqueueRequest{
		JobType:       "test.expired-cancel",
		SchemaVersion: "cip.job.v1",
		Payload:       map[string]any{},
		CorrelationID: "4c0b8b3d-2f8a-4f1a-9c2b-5a6d8e7f9012",
		MaxAttempts:   3,
	})
	if err != nil {
		t.Fatalf("enqueue job: %v", err)
	}
	claimed, err := repository.Claim(ctx, ClaimOptions{WorkerID: "worker-cancel-lost", LeaseDuration: time.Second})
	if err != nil {
		t.Fatalf("claim job: %v", err)
	}
	if claimed.ID != job.ID {
		t.Fatalf("claimed job ID = %s, want %s", claimed.ID, job.ID)
	}
	if err := repository.Cancel(ctx, job.ID); err != nil {
		t.Fatalf("request cancellation: %v", err)
	}
	if _, err := repository.pool.Exec(ctx,
		"UPDATE cip.compute_jobs SET lease_expires_at=NOW()-INTERVAL '1 second' WHERE id=$1", job.ID); err != nil {
		t.Fatalf("expire cancelled job lease: %v", err)
	}
	if _, err := repository.Claim(ctx, ClaimOptions{WorkerID: "worker-after-restart", LeaseDuration: 30 * time.Second}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("claim after expired cancellation = %v, want ErrNotFound", err)
	}
	finalized, err := repository.Get(ctx, job.ID)
	if err != nil {
		t.Fatalf("get finalized job: %v", err)
	}
	if finalized.Status != "cancelled" || finalized.CompletedAt == nil || finalized.LeaseOwner != "" {
		t.Fatalf("expired cancellation was not finalized: %+v", finalized)
	}
}

func TestWorkerRestartRecoveryRejectsStaleWorkerPostgresIntegration(t *testing.T) {
	repository, ctx := integrationRepository(t)
	job, err := repository.Enqueue(ctx, EnqueueRequest{
		JobType:       "test.worker-restart-recovery",
		SchemaVersion: "cip.job.v1",
		Payload:       map[string]any{"input": 1},
		CorrelationID: "4c0b8b3d-2f8a-4f1a-9c2b-5a6d8e7f9012",
		MaxAttempts:   3,
	})
	if err != nil {
		t.Fatalf("enqueue job: %v", err)
	}

	// Model an abrupt worker exit: its lease is left untouched until it expires.
	first, err := repository.Claim(ctx, ClaimOptions{WorkerID: "worker-before-restart", LeaseDuration: 30 * time.Second})
	if err != nil {
		t.Fatalf("claim before restart: %v", err)
	}
	if first.ID != job.ID {
		t.Fatalf("first claimed job = %s, want %s", first.ID, job.ID)
	}
	if _, err := repository.pool.Exec(ctx,
		"UPDATE cip.compute_jobs SET lease_expires_at=NOW()-INTERVAL '1 second' WHERE id=$1", job.ID); err != nil {
		t.Fatalf("simulate abandoned worker lease: %v", err)
	}

	// A replacement process claims the same durable job after restart.
	restarted, err := repository.Claim(ctx, ClaimOptions{WorkerID: "worker-after-restart", LeaseDuration: 30 * time.Second})
	if err != nil {
		t.Fatalf("claim after restart: %v", err)
	}
	if restarted.ID != first.ID || restarted.Attempts != first.Attempts+1 || restarted.LeaseOwner != "worker-after-restart" {
		t.Fatalf("unexpected recovered job: %+v", restarted)
	}

	// The old process must not be able to heartbeat, fail, or commit stale output.
	if _, err := repository.Heartbeat(ctx, job.ID, "worker-before-restart", 30*time.Second); !errors.Is(err, ErrLeaseLost) {
		t.Fatalf("stale heartbeat error = %v, want ErrLeaseLost", err)
	}
	if err := repository.Fail(ctx, job.ID, "worker-before-restart", JobError{
		Code: "STALE_WORKER", Message: "stale worker failure", Retryable: true,
	}, 0); !errors.Is(err, ErrLeaseLost) {
		t.Fatalf("stale failure error = %v, want ErrLeaseLost", err)
	}
	if err := repository.Complete(ctx, job.ID, "worker-before-restart", map[string]any{"result": "stale"}); !errors.Is(err, ErrLeaseLost) {
		t.Fatalf("stale completion error = %v, want ErrLeaseLost", err)
	}

	active, err := repository.Get(ctx, job.ID)
	if err != nil {
		t.Fatalf("get active recovered job: %v", err)
	}
	if active.Status != "running" || active.LeaseOwner != "worker-after-restart" || active.Attempts != 2 {
		t.Fatalf("stale worker changed recovered job: %+v", active)
	}

	if err := repository.Complete(ctx, job.ID, "worker-after-restart", map[string]any{"result": "fresh"}); err != nil {
		t.Fatalf("complete recovered job: %v", err)
	}
	completed, err := repository.Get(ctx, job.ID)
	if err != nil {
		t.Fatalf("get completed recovered job: %v", err)
	}
	if completed.Status != "succeeded" || completed.Result["result"] != "fresh" {
		t.Fatalf("unexpected recovered completion: %+v", completed)
	}
}

func TestQueueAdmissionAndPayloadBoundsPostgresIntegration(t *testing.T) {
	repository, ctx := integrationRepository(t)

	var pending int64
	if err := repository.pool.QueryRow(ctx,
		"SELECT COUNT(*) FROM cip.compute_jobs WHERE status IN ('queued','running')",
	).Scan(&pending); err != nil {
		t.Fatalf("count existing pending jobs: %v", err)
	}
	limited, err := NewRepositoryWithConfig(repository.pool, RepositoryConfig{MaxPendingJobs: pending + 1})
	if err != nil {
		t.Fatalf("create limited repository: %v", err)
	}

	request := EnqueueRequest{
		JobType:        "test.queue-capacity",
		SchemaVersion:  "cip.job.v1",
		Payload:        map[string]any{"value": "accepted"},
		CorrelationID:  "4c0b8b3d-2f8a-4f1a-9c2b-5a6d8e7f9012",
		IdempotencyKey: "queue-capacity-first",
	}
	first, err := limited.Enqueue(ctx, request)
	if err != nil {
		t.Fatalf("enqueue within capacity: %v", err)
	}
	if _, err := limited.Enqueue(ctx, EnqueueRequest{
		JobType:        "test.queue-capacity",
		SchemaVersion:  "cip.job.v1",
		Payload:        map[string]any{},
		CorrelationID:  request.CorrelationID,
		IdempotencyKey: "queue-capacity-second",
	}); !errors.Is(err, ErrQueueFull) {
		t.Fatalf("enqueue beyond capacity error = %v, want ErrQueueFull", err)
	}

	// Idempotent retries must still resolve to the original job while full.
	duplicate, err := limited.Enqueue(ctx, request)
	if err != nil {
		t.Fatalf("idempotent enqueue while full: %v", err)
	}
	if duplicate.ID != first.ID {
		t.Fatalf("idempotent enqueue returned %s, want %s", duplicate.ID, first.ID)
	}

	oversizedPayload := EnqueueRequest{
		JobType:       "test.oversized-payload",
		SchemaVersion: "cip.job.v1",
		Payload:       map[string]any{"data": strings.Repeat("x", MaxJobPayloadBytes)},
		CorrelationID: request.CorrelationID,
	}
	if _, err := repository.Enqueue(ctx, oversizedPayload); !errors.Is(err, ErrPayloadTooLarge) {
		t.Fatalf("oversized payload error = %v, want ErrPayloadTooLarge", err)
	}
}

func TestComputeResultSizeBoundPostgresIntegration(t *testing.T) {
	repository, ctx := integrationRepository(t)

	// This test needs to claim the job it just enqueued. Remove pending
	// leftovers from earlier integration tests so queue ordering is isolated.
	if _, err := repository.pool.Exec(ctx, `
		UPDATE cip.compute_jobs
		SET status='cancelled', lease_owner=NULL, lease_expires_at=NULL,
			completed_at=NOW(), updated_at=NOW()
		WHERE status IN ('queued', 'running')`); err != nil {
		t.Fatalf("clear pending jobs from prior integration tests: %v", err)
	}

	job, err := repository.Enqueue(ctx, EnqueueRequest{
		JobType:       "test.oversized-result",
		SchemaVersion: "cip.job.v1",
		Payload:       map[string]any{},
		CorrelationID: "4c0b8b3d-2f8a-4f1a-9c2b-5a6d8e7f9012",
	})
	if err != nil {
		t.Fatalf("enqueue job: %v", err)
	}
	claimed, err := repository.Claim(ctx, ClaimOptions{WorkerID: "worker-result-bound", LeaseDuration: 30 * time.Second})
	if err != nil {
		t.Fatalf("claim job: %v", err)
	}
	if claimed.ID != job.ID {
		t.Fatalf("claimed job ID = %s, want %s", claimed.ID, job.ID)
	}
	err = repository.Complete(ctx, job.ID, "worker-result-bound",
		map[string]any{"data": strings.Repeat("x", MaxJobResultBytes)})
	if !errors.Is(err, ErrResultTooLarge) {
		t.Fatalf("oversized result error = %v, want ErrResultTooLarge", err)
	}
	persisted, err := repository.Get(ctx, job.ID)
	if err != nil {
		t.Fatalf("get job after rejected result: %v", err)
	}
	if persisted.Status != "running" {
		t.Fatalf("job status after rejected result = %q, want running", persisted.Status)
	}
}

func TestConcurrentEnqueueRespectsQueueCapacityPostgresIntegration(t *testing.T) {
	repository, ctx := integrationRepository(t)
	var pending int64
	if err := repository.pool.QueryRow(ctx,
		"SELECT COUNT(*) FROM cip.compute_jobs WHERE status IN ('queued','running')",
	).Scan(&pending); err != nil {
		t.Fatalf("count existing pending jobs: %v", err)
	}
	const capacity = int64(3)
	limited, err := NewRepositoryWithConfig(repository.pool, RepositoryConfig{MaxPendingJobs: pending + capacity})
	if err != nil {
		t.Fatalf("create limited repository: %v", err)
	}

	type enqueueResult struct {
		err error
	}
	results := make(chan enqueueResult, 8)
	var workers sync.WaitGroup
	for i := 0; i < cap(results); i++ {
		workers.Add(1)
		go func(index int) {
			defer workers.Done()
			_, err := limited.Enqueue(ctx, EnqueueRequest{
				JobType:        "test.concurrent-capacity",
				SchemaVersion:  "cip.job.v1",
				Payload:        map[string]any{"index": index},
				CorrelationID:  "4c0b8b3d-2f8a-4f1a-9c2b-5a6d8e7f9012",
				IdempotencyKey: fmt.Sprintf("concurrent-capacity-%d", index),
			})
			results <- enqueueResult{err: err}
		}(i)
	}
	workers.Wait()
	close(results)

	accepted := 0
	rejected := 0
	for result := range results {
		switch {
		case result.err == nil:
			accepted++
		case errors.Is(result.err, ErrQueueFull):
			rejected++
		default:
			t.Fatalf("unexpected enqueue error: %v", result.err)
		}
	}
	if accepted != int(capacity) || rejected != cap(results)-int(capacity) {
		t.Fatalf("accepted=%d rejected=%d, want accepted=%d rejected=%d",
			accepted, rejected, capacity, cap(results)-int(capacity))
	}
}
