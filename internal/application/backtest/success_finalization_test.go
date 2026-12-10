package backtest

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	domain "github.com/Fatih918/crypto-tools/internal/backtest"
	"github.com/Fatih918/crypto-tools/internal/jobs"
	"github.com/Fatih918/crypto-tools/internal/platform/database"
)

func TestSuccessFinalizationRejectsInvalidRequest(t *testing.T) {
	service, err := NewSuccessFinalizationServiceWithRepositories(nil, nil, nil, nil)
	if err == nil || service != nil {
		t.Fatalf("constructor = (%v, %v), want error and nil service", service, err)
	}
}

const successFinalizationIntegrationLockID int64 = 0x43495054455354

func TestSuccessFinalizationPostgresAtomicCommitAndLeaseGuard(t *testing.T) {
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
	if _, err := conn.Exec(ctx, "SELECT pg_advisory_lock($1)", successFinalizationIntegrationLockID); err != nil {
		conn.Release()
		t.Fatalf("acquire integration test lock: %v", err)
	}
	defer func() {
		unlockCtx, unlockCancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer unlockCancel()
		_, _ = conn.Exec(unlockCtx, "SELECT pg_advisory_unlock($1)", successFinalizationIntegrationLockID)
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
	resultRepository, err := database.NewBacktestResultRepository(pool)
	if err != nil {
		t.Fatalf("create result repository: %v", err)
	}
	finalizer, err := NewSuccessFinalizationService(pool)
	if err != nil {
		t.Fatalf("create success finalizer: %v", err)
	}

	runID := "m13-7-3-1-" + time.Now().UTC().Format("20060102150405.000000000")
	manifest := submissionManifest(t, runID)
	submission, err := submissionService.Submit(ctx, SubmissionRequest{
		Manifest: manifest, CorrelationID: "4c0b8b3d-2f8a-4f1a-9c2b-5a6d8e7f9012",
	})
	if err != nil {
		t.Fatalf("submit run: %v", err)
	}

	const workerID = "m13-7-3-1-integration-worker"
	claimed, err := jobRepository.Claim(ctx, jobs.ClaimOptions{
		WorkerID: workerID, LeaseDuration: 30 * time.Second,
	})
	if err != nil {
		t.Fatalf("claim backtest job: %v", err)
	}
	if claimed.ID != submission.JobID || claimed.Payload["run_id"] != runID {
		t.Fatalf("claimed unexpected job: %+v", claimed)
	}
	startedAt := manifest.CreatedAt.Add(time.Microsecond)
	if err := runRepository.AppendStatus(ctx, runID, domain.BacktestRunRunning, startedAt); err != nil {
		t.Fatalf("mark run running: %v", err)
	}

	simulation := domain.PortfolioSimulationResult{
		RunID: runID, TradingCosts: domain.DefaultTradingCostPolicy(),
		CarryCosts: domain.DefaultCarryCostPolicy(),
		Trades:     []domain.TradeRecord{}, CarryRecords: []domain.PortfolioCarryRecord{},
		Rejections: []domain.PortfolioOrderRejection{},
		Equity: []domain.PortfolioEquityPoint{{
			At: manifest.Input.Range.End, Cash: "10000", Equity: "10000", OpenPositions: 0,
		}},
	}
	metrics, err := domain.CalculatePerformanceMetrics(domain.PerformanceMetricsRequest{
		Policy: domain.DefaultPerformancePolicy(), InitialEquity: "10000",
		EvaluationStart: manifest.Input.Range.Start, EvaluationEnd: manifest.Input.Range.End,
		Simulation: simulation,
	})
	if err != nil {
		t.Fatalf("calculate performance metrics: %v", err)
	}

	// Force the claimed lease to expire. Finalization must roll back result
	// rows and the succeeded run event when the queue lease is no longer owned.
	if _, err := pool.Exec(ctx, "UPDATE cip.compute_jobs SET lease_expires_at = NOW() - INTERVAL '1 second' WHERE id = $1", submission.JobID); err != nil {
		t.Fatalf("expire worker lease: %v", err)
	}
	failedAttempt := SuccessFinalizationRequest{
		RunID: runID, JobID: submission.JobID, WorkerID: workerID,
		FinishedAt: time.Now().UTC(), Simulation: simulation, Metrics: metrics,
	}
	if err := finalizer.Finalize(ctx, failedAttempt); !errors.Is(err, jobs.ErrLeaseLost) {
		t.Fatalf("finalize with expired lease error = %v, want ErrLeaseLost", err)
	}
	afterRollback, err := runRepository.Get(ctx, runID)
	if err != nil {
		t.Fatalf("read run after rejected finalization: %v", err)
	}
	if afterRollback.Status != domain.BacktestRunRunning {
		t.Fatalf("run status after rejected finalization = %q, want running", afterRollback.Status)
	}
	if _, _, err := resultRepository.Get(ctx, runID); !errors.Is(err, database.ErrBacktestResultNotFound) {
		t.Fatalf("result after rejected finalization error = %v, want not found", err)
	}

	// Claiming the expired job establishes a fresh lease; the same finalization
	// then commits all result and lifecycle writes together.
	reclaimed, err := jobRepository.Claim(ctx, jobs.ClaimOptions{
		WorkerID: workerID, LeaseDuration: 30 * time.Second,
	})
	if err != nil {
		t.Fatalf("reclaim expired backtest job: %v", err)
	}
	if reclaimed.ID != submission.JobID {
		t.Fatalf("reclaimed job ID = %q, want %q", reclaimed.ID, submission.JobID)
	}
	failedAttempt.FinishedAt = time.Now().UTC()
	if err := finalizer.Finalize(ctx, failedAttempt); err != nil {
		t.Fatalf("finalize successful run: %v", err)
	}

	completedRun, err := runRepository.Get(ctx, runID)
	if err != nil {
		t.Fatalf("read completed run: %v", err)
	}
	if completedRun.Status != domain.BacktestRunSucceeded || completedRun.FinishedAt == nil {
		t.Fatalf("unexpected completed run: %+v", completedRun)
	}
	completedJob, err := jobRepository.Get(ctx, submission.JobID)
	if err != nil {
		t.Fatalf("read completed queue job: %v", err)
	}
	if completedJob.Status != "succeeded" || completedJob.LeaseOwner != "" || completedJob.LeaseExpiresAt != nil {
		t.Fatalf("unexpected completed queue job: %+v", completedJob)
	}
	storedSimulation, storedMetrics, err := resultRepository.Get(ctx, runID)
	if err != nil {
		t.Fatalf("read finalized result: %v", err)
	}
	if storedSimulation.RunID != runID || len(storedSimulation.Equity) != 1 ||
		storedMetrics.TradeCount != 0 {
		t.Fatalf("unexpected finalized result: simulation=%+v metrics=%+v", storedSimulation, storedMetrics)
	}
}
