package experiment

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	appBacktest "github.com/Fatih918/crypto-tools/internal/application/backtest"
	domainBacktest "github.com/Fatih918/crypto-tools/internal/backtest"
	domainExperiment "github.com/Fatih918/crypto-tools/internal/experiment"
	"github.com/Fatih918/crypto-tools/internal/jobs"
	"github.com/Fatih918/crypto-tools/internal/platform/database"
	"github.com/Fatih918/crypto-tools/internal/workerprotocol"
	"github.com/Fatih918/crypto-tools/internal/workersupervisor"
)

type retryOnceAcceptancePipeline struct {
	delegate interface {
		Execute(context.Context, string) (appBacktest.ExecutionOutput, error)
	}
	calls  atomic.Int64
	mu     sync.Mutex
	runIDs []string
}

func (p *retryOnceAcceptancePipeline) Execute(ctx context.Context, runID string) (appBacktest.ExecutionOutput, error) {
	p.mu.Lock()
	p.runIDs = append(p.runIDs, runID)
	p.mu.Unlock()
	if p.calls.Add(1) == 1 {
		return appBacktest.ExecutionOutput{}, errors.New("injected transient acceptance failure")
	}
	return p.delegate.Execute(ctx, runID)
}

type retryAcceptanceExecutor struct {
	calls atomic.Int64
}

func (e *retryAcceptanceExecutor) Identity() domainBacktest.StrategyIdentity {
	return domainBacktest.StrategyIdentity{ID: "cip.test.trial-start", Version: 1}
}

func (e *retryAcceptanceExecutor) Execute(ctx context.Context, _ appBacktest.StrategyExecutionInput) ([]domainBacktest.PortfolioSignal, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	e.calls.Add(1)
	return []domainBacktest.PortfolioSignal{}, nil
}

type retryAcceptanceUnusedExecutor struct{}

func (retryAcceptanceUnusedExecutor) Execute(context.Context, workerprotocol.JobEnvelope) (workerprotocol.JobResult, error) {
	return workerprotocol.JobResult{}, errors.New("managed experiment job reached generic executor")
}

func TestExperimentPostgresWorkerAcceptanceRetriesSameM13Run(t *testing.T) {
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
	input.Dataset.ID = "m14-retry-acceptance-" + experimentID
	input.Dataset.ProviderID = providerID
	input.Dataset.Fingerprint = snapshot.Fingerprint
	input.Scopes = []domainBacktest.InstrumentScope{scope}
	input.Range = evaluationRange
	plan, err := domainExperiment.BuildPlan(trialStartTestDefinition(), input, []domainExperiment.ParameterGridDimension{
		{Name: "window", Values: []json.RawMessage{json.RawMessage("3")}},
		{Name: "threshold", Values: []json.RawMessage{json.RawMessage("1.0")}},
	}, int64(len(candles)), domainExperiment.DefaultResourceLimits())
	if err != nil {
		t.Fatalf("build retry acceptance plan: %v", err)
	}

	submitter, err := NewSubmissionService(pool, jobs.DefaultMaxPendingJobs)
	if err != nil {
		t.Fatalf("create experiment submitter: %v", err)
	}
	submission, err := submitter.Submit(ctx, SubmissionRequest{
		ExperimentID: experimentID, IdempotencyKey: "m14-retry-acceptance-" + experimentID,
		Plan: plan, CreatedAt: time.Now().UTC().Add(-time.Minute).Truncate(time.Microsecond),
		MaxAttempts: 2, Priority: 32767,
	})
	if err != nil {
		t.Fatalf("submit retry experiment: %v", err)
	}
	if len(submission.TrialJobs) != 1 {
		t.Fatalf("submitted %d trial jobs, want one", len(submission.TrialJobs))
	}

	queue, err := jobs.NewRepository(pool)
	if err != nil {
		t.Fatalf("create queue repository: %v", err)
	}
	runs, err := database.NewBacktestRunRepository(pool)
	if err != nil {
		t.Fatalf("create M13 run repository: %v", err)
	}
	resolver, err := appBacktest.NewPostgresDatasetResolverWithConfig(pool, appBacktest.PostgresDatasetResolverConfig{MaxCandles: 50000})
	if err != nil {
		t.Fatalf("create dataset resolver: %v", err)
	}
	registry := appBacktest.NewStrategyExecutorRegistry()
	strategyExecutor := &retryAcceptanceExecutor{}
	if err := registry.Register(strategyExecutor); err != nil {
		t.Fatalf("register test-only strategy: %v", err)
	}
	realPipeline, err := appBacktest.NewExecutionPipeline(runs, resolver, registry)
	if err != nil {
		t.Fatalf("create real M13 pipeline: %v", err)
	}
	faultPipeline := &retryOnceAcceptancePipeline{delegate: realPipeline}
	startService, err := NewTrialStartService(pool)
	if err != nil {
		t.Fatalf("create trial start service: %v", err)
	}
	finalizer, err := NewTrialFinalizationService(pool)
	if err != nil {
		t.Fatalf("create trial finalizer: %v", err)
	}
	handler, err := NewManagedHandler(faultPipeline, startService, finalizer, finalizer)
	if err != nil {
		t.Fatalf("create managed handler: %v", err)
	}
	supervisor, err := workersupervisor.New(queue, retryAcceptanceUnusedExecutor{}, workersupervisor.Config{
		WorkerID: "m14-retry-acceptance", LeaseDuration: 6 * time.Second,
		HeartbeatInterval: time.Second, PollInterval: 10 * time.Millisecond, RetryDelay: 20 * time.Millisecond,
		ManagedHandlers: map[string]workersupervisor.ManagedJobHandler{TrialExecuteJobType: handler},
	})
	if err != nil {
		t.Fatalf("create worker supervisor: %v", err)
	}

	workerCtx, stopWorker := context.WithCancel(ctx)
	workerDone := make(chan error, 1)
	go func() { workerDone <- supervisor.Run(workerCtx) }()
	jobID := submission.TrialJobs[0].ID
	var completed jobs.Job
	deadline := time.Now().Add(40 * time.Second)
	for time.Now().Before(deadline) {
		current, getErr := queue.Get(ctx, jobID)
		if getErr == nil && current.Status == "succeeded" {
			completed = current
			break
		}
		if getErr == nil && current.Status == "failed" {
			stopWorker()
			t.Fatalf("retryable trial ended permanently failed: %+v", current)
		}
		select {
		case workerErr := <-workerDone:
			stopWorker()
			t.Fatalf("worker stopped before retry completed: %v", workerErr)
		case <-time.After(20 * time.Millisecond):
		case <-ctx.Done():
			stopWorker()
			t.Fatalf("timed out waiting for retry: %v", ctx.Err())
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
	if completed.Status != "succeeded" || completed.Attempts != 2 {
		t.Fatalf("queue job = status %q attempts %d; want succeeded after exactly two claims", completed.Status, completed.Attempts)
	}
	if faultPipeline.calls.Load() != 2 {
		t.Fatalf("pipeline invoked %d times, want transient failure plus successful retry", faultPipeline.calls.Load())
	}
	if strategyExecutor.calls.Load() != 1 {
		t.Fatalf("M13 strategy executor invoked %d times, want once after injected failure", strategyExecutor.calls.Load())
	}
	faultPipeline.mu.Lock()
	runIDs := append([]string(nil), faultPipeline.runIDs...)
	faultPipeline.mu.Unlock()
	if len(runIDs) != 2 || runIDs[0] == "" || runIDs[0] != runIDs[1] {
		t.Fatalf("retry did not reuse the same M13 run: %v", runIDs)
	}

	runID, digest, err := acceptanceTrialResult(ctx, pool, plan.Trials[0].ID)
	if err != nil {
		t.Fatalf("read successful trial result: %v", err)
	}
	if runID != runIDs[0] || len(digest) != 64 {
		t.Fatalf("terminal trial binding run=%q digest=%q; expected run %q and SHA-256 digest", runID, digest, runIDs[0])
	}
	var runningEvents, failedEvents, succeededEvents int
	if err := pool.QueryRow(ctx, `
		SELECT COUNT(*) FILTER (WHERE event_type='running'),
		       COUNT(*) FILTER (WHERE event_type='failed'),
		       COUNT(*) FILTER (WHERE event_type='succeeded')
		FROM cip.experiment_trial_events WHERE trial_id=$1
	`, plan.Trials[0].ID).Scan(&runningEvents, &failedEvents, &succeededEvents); err != nil {
		t.Fatalf("read trial event lifecycle: %v", err)
	}
	if runningEvents != 1 || failedEvents != 0 || succeededEvents != 1 {
		t.Fatalf("trial events running=%d failed=%d succeeded=%d; want 1,0,1 for retry within one domain attempt",
			runningEvents, failedEvents, succeededEvents)
	}
	manifest, err := runs.Get(ctx, runID)
	if err != nil {
		t.Fatalf("read final M13 manifest: %v", err)
	}
	if manifest.Status != domainBacktest.BacktestRunSucceeded ||
		manifest.Input.Dataset.Fingerprint != snapshot.Fingerprint {
		t.Fatalf("retry did not preserve successful M13 run/dataset identity: %+v", manifest)
	}
}
