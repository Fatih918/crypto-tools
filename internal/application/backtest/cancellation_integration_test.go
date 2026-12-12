package backtest

import (
	"context"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	domain "github.com/Fatih918/crypto-tools/internal/backtest"
	"github.com/Fatih918/crypto-tools/internal/jobs"
	"github.com/Fatih918/crypto-tools/internal/platform/database"
)

func TestCancellationServicePostgresAtomicQueuedAndCooperativeRunning(t *testing.T) {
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
	if _, err := conn.Exec(ctx, "SELECT pg_advisory_lock($1)", submissionIntegrationLockID); err != nil {
		conn.Release()
		t.Fatalf("acquire integration test lock: %v", err)
	}
	defer func() {
		unlockCtx, unlockCancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer unlockCancel()
		_, _ = conn.Exec(unlockCtx, "SELECT pg_advisory_unlock($1)", submissionIntegrationLockID)
		conn.Release()
	}()

	if err := database.ApplyMigrations(ctx, pool); err != nil {
		t.Fatalf("apply migrations: %v", err)
	}
	if _, err := pool.Exec(ctx, "TRUNCATE TABLE cip.compute_jobs"); err != nil {
		t.Fatalf("reset compute queue: %v", err)
	}

	submitter, err := NewSubmissionService(pool, jobs.DefaultMaxPendingJobs)
	if err != nil {
		t.Fatalf("create submission service: %v", err)
	}
	canceller, err := NewCancellationService(pool)
	if err != nil {
		t.Fatalf("create cancellation service: %v", err)
	}
	runRepository, err := database.NewBacktestRunRepository(pool)
	if err != nil {
		t.Fatalf("create run repository: %v", err)
	}
	jobRepository, err := jobs.NewRepository(pool)
	if err != nil {
		t.Fatalf("create job repository: %v", err)
	}

	newRunID := func() string {
		return fmt.Sprintf("54000000-0000-4000-8000-%012d", time.Now().UTC().UnixNano()%1_000_000_000_000)
	}
	submit := func() (string, string) {
		t.Helper()
		runID := newRunID()
		manifest := submissionManifest(t, runID)
		result, submitErr := submitter.Submit(ctx, SubmissionRequest{Manifest: manifest, CorrelationID: runID})
		if submitErr != nil {
			t.Fatalf("submit run %s: %v", runID, submitErr)
		}
		return result.RunID, result.JobID
	}

	queuedRunID, queuedJobID := submit()
	queuedResult, err := canceller.Cancel(ctx, queuedRunID, time.Now().UTC().Truncate(time.Microsecond))
	if err != nil {
		t.Fatalf("cancel queued run: %v", err)
	}
	if queuedResult.State != "cancelled" {
		t.Fatalf("queued cancellation state = %q, want cancelled", queuedResult.State)
	}
	queuedRun, err := runRepository.Get(ctx, queuedRunID)
	if err != nil {
		t.Fatalf("read cancelled queued run: %v", err)
	}
	if queuedRun.Status != domain.BacktestRunCancelled || queuedRun.StartedAt != nil || queuedRun.FinishedAt == nil {
		t.Fatalf("queued cancellation fabricated a start or missed finish: %+v", queuedRun)
	}
	queuedJob, err := jobRepository.Get(ctx, queuedJobID)
	if err != nil {
		t.Fatalf("read cancelled queued job: %v", err)
	}
	if queuedJob.Status != "cancelled" || queuedJob.CompletedAt == nil {
		t.Fatalf("queued job was not cancelled: %+v", queuedJob)
	}

	// Repeated cancellation is idempotent and must not append a duplicate event.
	if _, err := canceller.Cancel(ctx, queuedRunID, time.Now().UTC().Truncate(time.Microsecond)); err != nil {
		t.Fatalf("repeat queued cancellation: %v", err)
	}
	var eventCount int
	if err := pool.QueryRow(ctx, "SELECT COUNT(*) FROM cip.backtest_run_events WHERE run_id=$1", queuedRunID).Scan(&eventCount); err != nil {
		t.Fatalf("count queued cancellation events: %v", err)
	}
	if eventCount != 2 {
		t.Fatalf("queued run has %d lifecycle events, want initial queued + cancelled", eventCount)
	}

	runningRunID, runningJobID := submit()
	claimed, err := jobRepository.Claim(ctx, jobs.ClaimOptions{WorkerID: "cancellation-worker", LeaseDuration: 30 * time.Second})
	if err != nil {
		t.Fatalf("claim running run: %v", err)
	}
	if claimed.ID != runningJobID {
		t.Fatalf("claimed job = %s, want %s", claimed.ID, runningJobID)
	}
	startFinalizer, err := NewStartFinalizationService(pool)
	if err != nil {
		t.Fatalf("create start finalizer: %v", err)
	}
	if err := startFinalizer.Finalize(ctx, StartFinalizationRequest{
		RunID: runningRunID, JobID: runningJobID, WorkerID: "cancellation-worker",
		StartedAt: time.Now().UTC().Truncate(time.Microsecond),
	}); err != nil {
		t.Fatalf("start run: %v", err)
	}

	runningResult, err := canceller.Cancel(ctx, runningRunID, time.Now().UTC().Truncate(time.Microsecond))
	if err != nil {
		t.Fatalf("request running cancellation: %v", err)
	}
	if runningResult.State != "cancellation_requested" {
		t.Fatalf("running cancellation state = %q, want cancellation_requested", runningResult.State)
	}
	pendingRun, err := runRepository.Get(ctx, runningRunID)
	if err != nil {
		t.Fatalf("read run after cancellation request: %v", err)
	}
	pendingJob, err := jobRepository.Get(ctx, runningJobID)
	if err != nil {
		t.Fatalf("read job after cancellation request: %v", err)
	}
	if pendingRun.Status != domain.BacktestRunRunning || pendingRun.FinishedAt != nil {
		t.Fatalf("running cancellation prematurely finalized run: %+v", pendingRun)
	}
	if pendingJob.Status != "running" || pendingJob.CancelRequestedAt == nil {
		t.Fatalf("running cancellation did not persist a cooperative request: %+v", pendingJob)
	}

	// Model the worker observing the request and acknowledging it through the
	// existing lease-guarded atomic failure/cancellation finalizer.
	failureFinalizer, err := NewFailureFinalizationService(pool)
	if err != nil {
		t.Fatalf("create failure finalizer: %v", err)
	}
	_, err = failureFinalizer.Finalize(ctx, FailureFinalizationRequest{
		RunID: runningRunID, JobID: runningJobID, WorkerID: "cancellation-worker",
		OccurredAt: time.Now().UTC().Add(time.Second).Truncate(time.Microsecond),
		Failure:    jobs.JobError{Code: "CANCELLED", Message: "worker acknowledged cancellation"},
	})
	if err != nil {
		t.Fatalf("finalize worker cancellation: %v", err)
	}
	finalRun, err := runRepository.Get(ctx, runningRunID)
	if err != nil {
		t.Fatalf("read finalized running run: %v", err)
	}
	finalJob, err := jobRepository.Get(ctx, runningJobID)
	if err != nil {
		t.Fatalf("read finalized running job: %v", err)
	}
	if finalRun.Status != domain.BacktestRunCancelled || finalRun.StartedAt == nil || finalRun.FinishedAt == nil {
		t.Fatalf("running run was not finalized as cancelled: %+v", finalRun)
	}
	if finalJob.Status != "cancelled" || finalJob.LeaseOwner != "" {
		t.Fatalf("running job was not finalized as cancelled: %+v", finalJob)
	}

	if _, err := canceller.Cancel(ctx, runningRunID, time.Now().UTC().Truncate(time.Microsecond)); err != nil {
		t.Fatalf("repeat terminal cancellation: %v", err)
	}
	// A retryable failure requeues the queue row while preserving the run's
	// running lifecycle. Cancellation during this retry window must still
	// append running -> cancelled rather than treating the run as never started.
	retryRunID, retryJobID := submit()
	retryClaim, err := jobRepository.Claim(ctx, jobs.ClaimOptions{WorkerID: "retry-cancellation-worker", LeaseDuration: 30 * time.Second})
	if err != nil {
		t.Fatalf("claim retry fixture: %v", err)
	}
	if retryClaim.ID != retryJobID {
		t.Fatalf("claimed retry fixture job = %s, want %s", retryClaim.ID, retryJobID)
	}
	retryStartedAt := time.Now().UTC().Truncate(time.Microsecond)
	if err := startFinalizer.Finalize(ctx, StartFinalizationRequest{
		RunID: retryRunID, JobID: retryJobID, WorkerID: "retry-cancellation-worker",
		StartedAt: retryStartedAt,
	}); err != nil {
		t.Fatalf("start retry fixture run: %v", err)
	}
	if _, err := failureFinalizer.Finalize(ctx, FailureFinalizationRequest{
		RunID: retryRunID, JobID: retryJobID, WorkerID: "retry-cancellation-worker",
		OccurredAt: retryStartedAt.Add(time.Second),
		Failure:    jobs.JobError{Code: "TEMPORARY", Message: "retry fixture", Retryable: true},
	}); err != nil {
		t.Fatalf("requeue retry fixture: %v", err)
	}
	requeuedJob, err := jobRepository.Get(ctx, retryJobID)
	if err != nil {
		t.Fatalf("read requeued job: %v", err)
	}
	if requeuedJob.Status != "queued" {
		t.Fatalf("retry queue status = %q, want queued", requeuedJob.Status)
	}
	retryCancel, err := canceller.Cancel(ctx, retryRunID, retryStartedAt.Add(2*time.Second))
	if err != nil {
		t.Fatalf("cancel run during retry window: %v", err)
	}
	if retryCancel.State != "cancelled" {
		t.Fatalf("retry-window cancellation state = %q, want cancelled", retryCancel.State)
	}
	retryRun, err := runRepository.Get(ctx, retryRunID)
	if err != nil {
		t.Fatalf("read retry-window cancelled run: %v", err)
	}
	retryJob, err := jobRepository.Get(ctx, retryJobID)
	if err != nil {
		t.Fatalf("read retry-window cancelled job: %v", err)
	}
	if retryRun.Status != domain.BacktestRunCancelled || retryRun.StartedAt == nil || retryRun.FinishedAt == nil {
		t.Fatalf("retry-window cancellation lost existing start: %+v", retryRun)
	}
	if retryJob.Status != "cancelled" {
		t.Fatalf("retry-window queue status = %q, want cancelled", retryJob.Status)
	}

	// If a worker disappears after a running cancellation request, queue lease
	// recovery may terminalize the queue row first. A repeated API cancellation
	// reconciles the still-running run lifecycle without adding a fake start.
	lostRunID, lostJobID := submit()
	lostClaim, err := jobRepository.Claim(ctx, jobs.ClaimOptions{WorkerID: "lost-cancellation-worker", LeaseDuration: time.Second})
	if err != nil {
		t.Fatalf("claim lost-worker fixture: %v", err)
	}
	if lostClaim.ID != lostJobID {
		t.Fatalf("claimed lost-worker fixture job = %s, want %s", lostClaim.ID, lostJobID)
	}
	lostStartedAt := time.Now().UTC().Truncate(time.Microsecond)
	if err := startFinalizer.Finalize(ctx, StartFinalizationRequest{
		RunID: lostRunID, JobID: lostJobID, WorkerID: "lost-cancellation-worker",
		StartedAt: lostStartedAt,
	}); err != nil {
		t.Fatalf("start lost-worker fixture run: %v", err)
	}
	if err := jobRepository.Cancel(ctx, lostJobID); err != nil {
		t.Fatalf("request cancellation for lost worker: %v", err)
	}
	if _, err := pool.Exec(ctx,
		"UPDATE cip.compute_jobs SET lease_expires_at=NOW()-INTERVAL '1 second' WHERE id=$1",
		lostJobID,
	); err != nil {
		t.Fatalf("expire lost-worker cancellation lease: %v", err)
	}
	if _, err := jobRepository.Claim(ctx, jobs.ClaimOptions{WorkerID: "recovery-worker", LeaseDuration: 30 * time.Second}); !errors.Is(err, jobs.ErrNotFound) {
		t.Fatalf("claim after expired cancellation = %v, want ErrNotFound", err)
	}
	queueCancelled, err := jobRepository.Get(ctx, lostJobID)
	if err != nil {
		t.Fatalf("read queue after lease recovery: %v", err)
	}
	runBeforeReconcile, err := runRepository.Get(ctx, lostRunID)
	if err != nil {
		t.Fatalf("read run before cancellation reconciliation: %v", err)
	}
	if queueCancelled.Status != "cancelled" || runBeforeReconcile.Status != domain.BacktestRunRunning {
		t.Fatalf("unexpected pre-reconciliation state: queue=%q run=%q", queueCancelled.Status, runBeforeReconcile.Status)
	}
	reconciled, err := canceller.Cancel(ctx, lostRunID, time.Now().UTC().Add(time.Second).Truncate(time.Microsecond))
	if err != nil {
		t.Fatalf("reconcile expired-worker cancellation: %v", err)
	}
	if reconciled.State != "cancelled" {
		t.Fatalf("reconciled cancellation state = %q, want cancelled", reconciled.State)
	}
	reconciledRun, err := runRepository.Get(ctx, lostRunID)
	if err != nil {
		t.Fatalf("read reconciled run: %v", err)
	}
	if reconciledRun.Status != domain.BacktestRunCancelled || reconciledRun.StartedAt == nil || reconciledRun.FinishedAt == nil {
		t.Fatalf("expired-worker cancellation was not reconciled: %+v", reconciledRun)
	}

	if _, err := canceller.Cancel(ctx, "54000000-0000-4000-8000-999999999999", time.Now().UTC().Truncate(time.Microsecond)); !errors.Is(err, ErrBacktestCancellationNotFound) {
		t.Fatalf("missing run cancellation error = %v, want not found", err)
	}
}
