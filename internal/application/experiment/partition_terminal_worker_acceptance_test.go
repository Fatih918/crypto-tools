package experiment

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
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

type partitionRetryOncePipeline struct {
	delegate interface {
		Execute(context.Context, string) (appBacktest.ExecutionOutput, error)
	}
	calls  atomic.Int64
	mu     sync.Mutex
	runIDs []string
}

func (p *partitionRetryOncePipeline) Execute(ctx context.Context, runID string) (appBacktest.ExecutionOutput, error) {
	p.mu.Lock()
	p.runIDs = append(p.runIDs, runID)
	p.mu.Unlock()
	if p.calls.Add(1) == 1 {
		return appBacktest.ExecutionOutput{}, errors.New("injected transient partition acceptance failure")
	}
	return p.delegate.Execute(ctx, runID)
}

type partitionPermanentFailurePipeline struct{}

func (partitionPermanentFailurePipeline) Execute(context.Context, string) (appBacktest.ExecutionOutput, error) {
	return appBacktest.ExecutionOutput{}, permanentPartitionJobError(
		"PARTITION_ACCEPTANCE_PERMANENT", errors.New("injected permanent partition failure"),
	)
}

type partitionCancellationPipeline struct{ started chan struct{} }

func (p *partitionCancellationPipeline) Execute(ctx context.Context, _ string) (appBacktest.ExecutionOutput, error) {
	close(p.started)
	<-ctx.Done()
	return appBacktest.ExecutionOutput{}, ctx.Err()
}

type partitionTerminalAcceptanceResult struct {
	job       jobs.Job
	runID     string
	eventType string
	errorCode string
	runStatus domainBacktest.BacktestRunStatus
}

func TestPartitionPostgresWorkerAcceptanceRetriesSameM13Run(t *testing.T) {
	pool, ctx, cancel, queue, runs, jobsToRun, pipeline := setupPartitionTerminalAcceptance(t, 2)
	defer cancel()
	retry := &partitionRetryOncePipeline{delegate: pipeline}
	result := executePartitionTerminalAcceptance(t, pool, ctx, queue, runs, jobsToRun, retry, nil)
	if result.job.Status != "succeeded" || result.job.Attempts != 2 {
		t.Fatalf("retry queue status=%q attempts=%d; want succeeded after 2 attempts", result.job.Status, result.job.Attempts)
	}
	if result.runStatus != domainBacktest.BacktestRunSucceeded || result.eventType != "succeeded" {
		t.Fatalf("retry terminal state run=%q event=%q; want succeeded", result.runStatus, result.eventType)
	}
	retry.mu.Lock()
	ids := append([]string(nil), retry.runIDs...)
	retry.mu.Unlock()
	if len(ids) != 2 || ids[0] == "" || ids[0] != ids[1] {
		t.Fatalf("retry used different M13 runs: %#v", ids)
	}
}

func TestPartitionPostgresWorkerAcceptancePermanentFailure(t *testing.T) {
	pool, ctx, cancel, queue, runs, jobsToRun, _ := setupPartitionTerminalAcceptance(t, 1)
	defer cancel()
	result := executePartitionTerminalAcceptance(t, pool, ctx, queue, runs, jobsToRun, partitionPermanentFailurePipeline{}, nil)
	if result.job.Status != "failed" || result.job.Attempts != 1 {
		t.Fatalf("permanent failure queue status=%q attempts=%d; want failed after one attempt", result.job.Status, result.job.Attempts)
	}
	if result.runStatus != domainBacktest.BacktestRunFailed || result.eventType != "failed" ||
		result.errorCode != "PARTITION_ACCEPTANCE_PERMANENT" {
		t.Fatalf("permanent terminal state run=%q event=%q error=%q", result.runStatus, result.eventType, result.errorCode)
	}
}

func TestPartitionPostgresWorkerAcceptanceCancellation(t *testing.T) {
	pool, ctx, cancel, queue, runs, jobsToRun, _ := setupPartitionTerminalAcceptance(t, 2)
	defer cancel()
	pipeline := &partitionCancellationPipeline{started: make(chan struct{})}
	result := executePartitionTerminalAcceptance(t, pool, ctx, queue, runs, jobsToRun, pipeline, pipeline.started)
	if result.job.Status != "cancelled" || result.runStatus != domainBacktest.BacktestRunCancelled ||
		result.eventType != "cancelled" || result.errorCode != "" {
		t.Fatalf("cancellation terminal state queue=%q run=%q event=%q error=%q",
			result.job.Status, result.runStatus, result.eventType, result.errorCode)
	}
}

func setupPartitionTerminalAcceptance(t *testing.T, maxAttempts int) (
	*pgxpool.Pool, context.Context, context.CancelFunc, *jobs.Repository,
	*database.BacktestRunRepository, []jobs.Job, *appBacktest.ExecutionPipeline,
) {
	t.Helper()
	pool := openExperimentSubmissionDatabase(t)
	ctx, cancel := context.WithTimeout(context.Background(), 75*time.Second)
	experimentID := submissionUUID(t)
	providerID, scope, evaluationRange, candles := insertExperimentAcceptanceFixture(t, ctx, pool)
	snapshot, err := appBacktest.BuildDatasetSnapshot(providerID, []domainBacktest.InstrumentScope{scope}, evaluationRange, candles)
	if err != nil {
		cancel()
		t.Fatalf("build terminal dataset snapshot: %v", err)
	}
	input := trialStartTestInput()
	input.Dataset.ID = "m14-partition-terminal-" + experimentID
	input.Dataset.ProviderID = providerID
	input.Dataset.Fingerprint = snapshot.Fingerprint
	input.Scopes = []domainBacktest.InstrumentScope{scope}
	input.Range = evaluationRange
	plan, err := domainExperiment.BuildPlan(trialStartTestDefinition(), input, []domainExperiment.ParameterGridDimension{
		{Name: "window", Values: []json.RawMessage{json.RawMessage("3")}},
		{Name: "threshold", Values: []json.RawMessage{json.RawMessage("1.0")}},
	}, int64(len(candles)), domainExperiment.DefaultResourceLimits())
	if err != nil {
		cancel()
		t.Fatalf("build terminal plan: %v", err)
	}
	createdAt := time.Now().UTC().Add(-time.Minute).Truncate(time.Microsecond)
	submitter, err := NewSubmissionService(pool, jobs.DefaultMaxPendingJobs)
	if err != nil {
		cancel()
		t.Fatalf("create terminal submitter: %v", err)
	}
	submission, err := submitter.Submit(ctx, SubmissionRequest{
		ExperimentID: experimentID, IdempotencyKey: "m14-partition-terminal-" + experimentID,
		Plan: plan, CreatedAt: createdAt, MaxAttempts: 2, Priority: 32767,
	})
	if err != nil {
		cancel()
		t.Fatalf("persist terminal experiment: %v", err)
	}
	if len(submission.TrialJobs) != 1 {
		cancel()
		t.Fatalf("submitted %d parent jobs, want 1", len(submission.TrialJobs))
	}
	queue, err := jobs.NewRepository(pool)
	if err != nil {
		cancel()
		t.Fatalf("create terminal queue: %v", err)
	}
	if err := queue.Cancel(ctx, submission.TrialJobs[0].ID); err != nil {
		cancel()
		t.Fatalf("cancel parent trial job: %v", err)
	}
	cancelUnrelatedQueuedExperimentJobs(t, ctx, pool, queue, experimentID)

	chronological, err := domainExperiment.BuildChronologicalSplit(snapshot.Fingerprint, evaluationRange, []domainBacktest.InstrumentScope{scope}, domainExperiment.DefaultSplitRatios())
	if err != nil {
		cancel()
		t.Fatalf("build terminal chronological split: %v", err)
	}
	split, err := domainExperiment.ApplyPurgeEmbargo(chronological, domainExperiment.PurgeEmbargoPolicy{PurgeDuration: time.Hour, EmbargoDuration: time.Hour})
	if err != nil {
		cancel()
		t.Fatalf("build terminal leakage-safe split: %v", err)
	}
	dispatcher, err := NewPartitionDispatchService(pool, jobs.DefaultMaxPendingJobs)
	if err != nil {
		cancel()
		t.Fatalf("create terminal partition dispatcher: %v", err)
	}
	dispatch, err := dispatcher.DispatchAll(ctx, PartitionDispatchRequest{
		ExperimentID: experimentID, Split: split, CreatedAt: createdAt, Priority: 32767, MaxAttempts: maxAttempts,
	})
	if err != nil {
		cancel()
		t.Fatalf("dispatch terminal partition job: %v", err)
	}
	if len(dispatch.Jobs) != 2 {
		cancel()
		t.Fatalf("dispatched %d jobs, want train and validation", len(dispatch.Jobs))
	}
	// Keep one partition under test; cancel its sibling before starting the
	// supervisor so it cannot be claimed by the same worker.
	if err := queue.Cancel(ctx, dispatch.Jobs[1].ID); err != nil {
		cancel()
		t.Fatalf("cancel unused sibling partition job: %v", err)
	}
	runs, err := database.NewBacktestRunRepository(pool)
	if err != nil {
		cancel()
		t.Fatalf("create terminal M13 repository: %v", err)
	}
	resolver, err := appBacktest.NewPostgresDatasetResolverWithConfig(pool, appBacktest.PostgresDatasetResolverConfig{MaxCandles: 50000})
	if err != nil {
		cancel()
		t.Fatalf("create terminal dataset resolver: %v", err)
	}
	registry := appBacktest.NewStrategyExecutorRegistry()
	if err := registry.Register(&partitionAcceptanceExecutor{}); err != nil {
		cancel()
		t.Fatalf("register terminal test strategy: %v", err)
	}
	pipeline, err := appBacktest.NewExecutionPipeline(runs, resolver, registry)
	if err != nil {
		cancel()
		t.Fatalf("create terminal M13 pipeline: %v", err)
	}
	return pool, ctx, cancel, queue, runs, dispatch.Jobs[:1], pipeline
}

func executePartitionTerminalAcceptance(
	t *testing.T,
	pool *pgxpool.Pool,
	ctx context.Context,
	queue *jobs.Repository,
	runs *database.BacktestRunRepository,
	targetJobs []jobs.Job,
	pipeline interface {
		Execute(context.Context, string) (appBacktest.ExecutionOutput, error)
	},
	started <-chan struct{},
) partitionTerminalAcceptanceResult {
	t.Helper()
	handler, err := NewPostgresManagedPartitionHandler(pool, pipeline)
	if err != nil {
		t.Fatalf("create terminal partition handler: %v", err)
	}
	supervisor, err := workersupervisor.New(queue, partitionAcceptanceUnusedExecutor{}, workersupervisor.Config{
		WorkerID: "m14-partition-terminal-acceptance", LeaseDuration: 6 * time.Second,
		HeartbeatInterval: 100 * time.Millisecond, PollInterval: 10 * time.Millisecond, RetryDelay: 20 * time.Millisecond,
		ManagedHandlers: map[string]workersupervisor.ManagedJobHandler{PartitionExecuteJobType: handler},
	})
	if err != nil {
		t.Fatalf("create terminal worker supervisor: %v", err)
	}
	workerCtx, stop := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { done <- supervisor.Run(workerCtx) }()
	jobID := targetJobs[0].ID
	if started != nil {
		select {
		case <-started:
			if err := queue.Cancel(ctx, jobID); err != nil {
				stop()
				t.Fatalf("request durable partition cancellation: %v", err)
			}
		case <-ctx.Done():
			stop()
			t.Fatalf("partition pipeline did not start: %v", ctx.Err())
		}
	}
	var completed jobs.Job
	deadline := time.Now().Add(55 * time.Second)
	for time.Now().Before(deadline) {
		current, getErr := queue.Get(ctx, jobID)
		if getErr == nil && (current.Status == "succeeded" || current.Status == "failed" || current.Status == "cancelled") {
			completed = current
			break
		}
		select {
		case workerErr := <-done:
			stop()
			t.Fatalf("partition worker stopped before terminal status: %v", workerErr)
		case <-time.After(20 * time.Millisecond):
		case <-ctx.Done():
			stop()
			t.Fatalf("partition terminal acceptance timed out: %v", ctx.Err())
		}
	}
	stop()
	select {
	case workerErr := <-done:
		if workerErr != nil {
			t.Fatalf("partition worker shutdown: %v", workerErr)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("partition worker did not stop")
	}
	if completed.ID == "" {
		t.Fatal("partition queue job did not reach terminal state")
	}
	var runID, eventType, errorCode string
	if err := pool.QueryRow(ctx, `
		SELECT backtest_run_id,event_type,COALESCE(error_code,'')
		FROM cip.experiment_partition_execution_events
		WHERE partition_execution_id=$1 ORDER BY event_id DESC LIMIT 1
	`, targetJobs[0].Payload["partition_execution_id"]).Scan(&runID, &eventType, &errorCode); err != nil {
		t.Fatalf("read terminal partition event: %v", err)
	}
	manifest, err := runs.Get(ctx, runID)
	if err != nil {
		t.Fatalf("read terminal M13 run: %v", err)
	}
	return partitionTerminalAcceptanceResult{job: completed, runID: runID, eventType: eventType, errorCode: errorCode, runStatus: manifest.Status}
}
