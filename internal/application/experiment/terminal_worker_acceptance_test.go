package experiment

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	appBacktest "github.com/Fatih918/crypto-tools/internal/application/backtest"
	domainBacktest "github.com/Fatih918/crypto-tools/internal/backtest"
	domainExperiment "github.com/Fatih918/crypto-tools/internal/experiment"
	"github.com/Fatih918/crypto-tools/internal/jobs"
	"github.com/Fatih918/crypto-tools/internal/platform/database"
	"github.com/Fatih918/crypto-tools/internal/workersupervisor"
	"github.com/jackc/pgx/v5/pgxpool"
)

type permanentFailureAcceptancePipeline struct{}

func (permanentFailureAcceptancePipeline) Execute(context.Context, string) (appBacktest.ExecutionOutput, error) {
	return appBacktest.ExecutionOutput{}, permanentTrialJobError(
		"ACCEPTANCE_PERMANENT_FAILURE",
		errors.New("injected permanent acceptance failure"),
	)
}

type cancellationAcceptancePipeline struct{ started chan struct{} }

func (p *cancellationAcceptancePipeline) Execute(ctx context.Context, _ string) (appBacktest.ExecutionOutput, error) {
	close(p.started)
	<-ctx.Done()
	return appBacktest.ExecutionOutput{}, ctx.Err()
}

func TestExperimentPostgresWorkerAcceptancePermanentFailure(t *testing.T) {
	result := runTerminalWorkerAcceptance(t, permanentFailureAcceptancePipeline{}, false)
	if result.job.Status != "failed" || result.job.Attempts != 1 {
		t.Fatalf("queue job = status %q attempts %d; want failed after one claim", result.job.Status, result.job.Attempts)
	}
	if result.runStatus != domainBacktest.BacktestRunFailed {
		t.Fatalf("M13 run status = %q, want failed", result.runStatus)
	}
	if result.eventType != "failed" || result.errorCode != "ACCEPTANCE_PERMANENT_FAILURE" {
		t.Fatalf("trial terminal event = %q error=%q; want permanent failed event", result.eventType, result.errorCode)
	}
	if result.job.Error["code"] != "ACCEPTANCE_PERMANENT_FAILURE" {
		t.Fatalf("queue error = %#v; want permanent failure code", result.job.Error)
	}
}

func TestExperimentPostgresWorkerAcceptanceCancellation(t *testing.T) {
	pipeline := &cancellationAcceptancePipeline{started: make(chan struct{})}
	result := runTerminalWorkerAcceptance(t, pipeline, true)
	if result.job.Status != "cancelled" {
		t.Fatalf("queue status = %q, want cancelled", result.job.Status)
	}
	if result.runStatus != domainBacktest.BacktestRunCancelled {
		t.Fatalf("M13 run status = %q, want cancelled", result.runStatus)
	}
	if result.eventType != "cancelled" || result.errorCode != "" {
		t.Fatalf("trial terminal event = %q error=%q; want cancelled without failure code", result.eventType, result.errorCode)
	}
}

type terminalAcceptanceResult struct {
	job       jobs.Job
	runStatus domainBacktest.BacktestRunStatus
	eventType string
	errorCode string
}

type terminalAcceptancePipeline interface {
	Execute(context.Context, string) (appBacktest.ExecutionOutput, error)
}

func runTerminalWorkerAcceptance(t *testing.T, pipeline terminalAcceptancePipeline, cancelDuringExecution bool) terminalAcceptanceResult {
	t.Helper()
	pool := openExperimentSubmissionDatabase(t)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	experimentID := submissionUUID(t)
	providerID, scope, evaluationRange, candles := insertExperimentAcceptanceFixture(t, ctx, pool)
	snapshot, err := appBacktest.BuildDatasetSnapshot(providerID, []domainBacktest.InstrumentScope{scope}, evaluationRange, candles)
	if err != nil {
		t.Fatalf("build immutable dataset snapshot: %v", err)
	}
	input := trialStartTestInput()
	input.Dataset.ID = "m14-terminal-acceptance-" + experimentID
	input.Dataset.ProviderID = providerID
	input.Dataset.Fingerprint = snapshot.Fingerprint
	input.Scopes = []domainBacktest.InstrumentScope{scope}
	input.Range = evaluationRange
	plan, err := domainExperiment.BuildPlan(trialStartTestDefinition(), input, []domainExperiment.ParameterGridDimension{
		{Name: "window", Values: []json.RawMessage{json.RawMessage("3")}},
		{Name: "threshold", Values: []json.RawMessage{json.RawMessage("1.0")}},
	}, int64(len(candles)), domainExperiment.DefaultResourceLimits())
	if err != nil {
		t.Fatalf("build terminal acceptance plan: %v", err)
	}
	if plan.BaseInput.Dataset.Fingerprint != snapshot.Fingerprint {
		t.Fatalf("built plan lost dataset fingerprint: base input=%q snapshot=%q", plan.BaseInput.Dataset.Fingerprint, snapshot.Fingerprint)
	}

	submitter, err := NewSubmissionService(pool, jobs.DefaultMaxPendingJobs)
	if err != nil {
		t.Fatalf("create experiment submitter: %v", err)
	}
	submission, err := submitter.Submit(ctx, SubmissionRequest{
		ExperimentID:   experimentID,
		IdempotencyKey: "m14-terminal-acceptance-" + experimentID,
		Plan:           plan,
		CreatedAt:      time.Now().UTC().Add(-time.Minute).Truncate(time.Microsecond),
		MaxAttempts:    3,
		Priority:       32767,
	})
	if err != nil {
		t.Fatalf("submit terminal acceptance experiment: %v", err)
	}
	if len(submission.TrialJobs) != 1 {
		t.Fatalf("submitted %d jobs, want one", len(submission.TrialJobs))
	}
	experimentRepository, err := database.NewExperimentRepository(pool)
	if err != nil {
		t.Fatalf("create experiment repository for persisted-plan assertion: %v", err)
	}
	persistedPlan, err := experimentRepository.Get(ctx, experimentID)
	if err != nil {
		t.Fatalf("read persisted plan before worker start: %v", err)
	}
	if persistedPlan.BaseInput.Dataset.Fingerprint != snapshot.Fingerprint {
		t.Fatalf("persisted plan lost dataset fingerprint: base input=%q snapshot=%q", persistedPlan.BaseInput.Dataset.Fingerprint, snapshot.Fingerprint)
	}
	readTx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin transaction for persisted-plan read assertion: %v", err)
	}
	transactionPlan, readErr := experimentRepository.GetInTx(ctx, readTx, experimentID)
	_ = readTx.Rollback(ctx)
	if readErr != nil {
		t.Fatalf("read persisted plan through worker transaction path: %v", readErr)
	}
	if transactionPlan.BaseInput.Dataset.Fingerprint != snapshot.Fingerprint {
		t.Fatalf("transactional plan read lost dataset fingerprint: base input=%q snapshot=%q", transactionPlan.BaseInput.Dataset.Fingerprint, snapshot.Fingerprint)
	}

	queue, err := jobs.NewRepository(pool)
	if err != nil {
		t.Fatalf("create queue repository: %v", err)
	}
	cancelUnrelatedQueuedExperimentJobs(t, ctx, pool, queue, experimentID)
	runs, err := database.NewBacktestRunRepository(pool)
	if err != nil {
		t.Fatalf("create M13 run repository: %v", err)
	}
	resolver, err := appBacktest.NewPostgresDatasetResolverWithConfig(pool, appBacktest.PostgresDatasetResolverConfig{MaxCandles: 50000})
	if err != nil {
		t.Fatalf("create dataset resolver: %v", err)
	}
	registry := appBacktest.NewStrategyExecutorRegistry()
	executor := &retryAcceptanceExecutor{}
	if err := registry.Register(executor); err != nil {
		t.Fatalf("register test-only strategy executor: %v", err)
	}
	realPipeline, err := appBacktest.NewExecutionPipeline(runs, resolver, registry)
	if err != nil {
		t.Fatalf("create real M13 pipeline: %v", err)
	}
	if pipeline == nil {
		pipeline = realPipeline
	}
	handler, err := NewPostgresManagedHandler(pool, pipeline)
	if err != nil {
		t.Fatalf("create managed handler: %v", err)
	}
	supervisor, err := workersupervisor.New(queue, retryAcceptanceUnusedExecutor{}, workersupervisor.Config{
		WorkerID:          "m14-terminal-acceptance",
		LeaseDuration:     6 * time.Second,
		HeartbeatInterval: 100 * time.Millisecond,
		PollInterval:      10 * time.Millisecond,
		RetryDelay:        20 * time.Millisecond,
		ManagedHandlers:   map[string]workersupervisor.ManagedJobHandler{TrialExecuteJobType: handler},
	})
	if err != nil {
		t.Fatalf("create worker supervisor: %v", err)
	}

	workerCtx, stopWorker := context.WithCancel(ctx)
	workerDone := make(chan error, 1)
	go func() { workerDone <- supervisor.Run(workerCtx) }()
	jobID := submission.TrialJobs[0].ID
	if cancelDuringExecution {
		blocking, ok := pipeline.(*cancellationAcceptancePipeline)
		if !ok {
			stopWorker()
			t.Fatal("cancellation acceptance requires blocking pipeline")
		}
		select {
		case <-blocking.started:
			if err := queue.Cancel(ctx, jobID); err != nil {
				stopWorker()
				t.Fatalf("request durable queue cancellation: %v", err)
			}
		case <-ctx.Done():
			stopWorker()
			t.Fatalf("pipeline did not start before timeout: %v", ctx.Err())
		}
	}

	var completed jobs.Job
	deadline := time.Now().Add(45 * time.Second)
	for time.Now().Before(deadline) {
		current, getErr := queue.Get(ctx, jobID)
		if getErr == nil && (current.Status == "failed" || current.Status == "cancelled") {
			completed = current
			break
		}
		select {
		case workerErr := <-workerDone:
			stopWorker()
			t.Fatalf("worker stopped before terminal transition: %v", workerErr)
		case <-time.After(20 * time.Millisecond):
		case <-ctx.Done():
			stopWorker()
			t.Fatalf("timed out waiting for terminal transition: %v", ctx.Err())
		}
	}
	stopWorker()
	select {
	case workerErr := <-workerDone:
		if workerErr != nil {
			t.Fatalf("worker shutdown: %v", workerErr)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("worker did not stop")
	}
	if completed.ID == "" {
		t.Fatal("queue job did not reach a terminal state")
	}

	var runID, eventType, errorCode string
	if err := pool.QueryRow(ctx, `
		SELECT backtest_run_id, event_type, COALESCE(error_code, '')
		FROM cip.experiment_trial_events
		WHERE trial_id=$1 ORDER BY event_id DESC LIMIT 1
	`, plan.Trials[0].ID).Scan(&runID, &eventType, &errorCode); err != nil {
		t.Fatalf("read terminal trial event: %v", err)
	}
	manifest, err := runs.Get(ctx, runID)
	if err != nil {
		t.Fatalf("read terminal M13 run: %v", err)
	}
	var terminalEvents int
	if err := pool.QueryRow(ctx, `
		SELECT COUNT(*) FROM cip.experiment_trial_events
		WHERE trial_id=$1 AND event_type IN ('failed','cancelled','succeeded')
	`, plan.Trials[0].ID).Scan(&terminalEvents); err != nil {
		t.Fatalf("count terminal trial events: %v", err)
	}
	if terminalEvents != 1 {
		t.Fatalf("trial has %d terminal events, want exactly one", terminalEvents)
	}
	return terminalAcceptanceResult{job: completed, runStatus: manifest.Status, eventType: eventType, errorCode: errorCode}
}

// WorkerSupervisor claims from the shared durable queue, not from a job-type
// or experiment-specific queue. Integration tests share one PostgreSQL DB, so
// stale queued experiment jobs from producer-only tests must not be consumed by
// this acceptance worker. The database advisory lock in
// openExperimentSubmissionDatabase serializes these test fixtures.
func cancelUnrelatedQueuedExperimentJobs(t *testing.T, ctx context.Context, pool *pgxpool.Pool, queue *jobs.Repository, experimentID string) {
	t.Helper()
	rows, err := pool.Query(ctx, `
		SELECT id::text FROM cip.compute_jobs
		WHERE job_type=$1 AND status='queued' AND correlation_id <> $2::uuid
		ORDER BY priority DESC, available_at, created_at
	`, TrialExecuteJobType, experimentID)
	if err != nil {
		t.Fatalf("list unrelated queued experiment jobs: %v", err)
	}
	var staleIDs []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			t.Fatalf("scan unrelated queued experiment job: %v", err)
		}
		staleIDs = append(staleIDs, id)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		t.Fatalf("iterate unrelated queued experiment jobs: %v", err)
	}
	rows.Close()
	for _, id := range staleIDs {
		if err := queue.Cancel(ctx, id); err != nil {
			t.Fatalf("cancel unrelated queued experiment job %s: %v", id, err)
		}
	}
}
