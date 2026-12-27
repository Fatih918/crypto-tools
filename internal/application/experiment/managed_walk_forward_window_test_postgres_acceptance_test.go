package experiment

import (
	"context"
	"encoding/json"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	appBacktest "github.com/Fatih918/crypto-tools/internal/application/backtest"
	domainBacktest "github.com/Fatih918/crypto-tools/internal/backtest"
	domainExperiment "github.com/Fatih918/crypto-tools/internal/experiment"
	"github.com/Fatih918/crypto-tools/internal/jobs"
	"github.com/Fatih918/crypto-tools/internal/platform/database"
	"github.com/Fatih918/crypto-tools/internal/workersupervisor"
)

type walkForwardRetryAcceptanceResolver struct {
	delegate interface {
		Resolve(context.Context, domainBacktest.BacktestRunManifest) (appBacktest.DatasetSnapshot, error)
	}
	calls atomic.Int64
}

func (r *walkForwardRetryAcceptanceResolver) Resolve(
	ctx context.Context, manifest domainBacktest.BacktestRunManifest,
) (appBacktest.DatasetSnapshot, error) {
	if r.calls.Add(1) == 1 {
		return appBacktest.DatasetSnapshot{}, errors.New("injected transient walk-forward dataset resolver failure")
	}
	return r.delegate.Resolve(ctx, manifest)
}

func TestManagedWalkForwardWindowTestWorkerPostgresRetryAcceptance(t *testing.T) {
	pool := openExperimentSubmissionDatabase(t)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	experimentID := submissionUUID(t)
	providerID, scope, sourceRange, candles := insertExperimentAcceptanceFixture(t, ctx, pool)
	snapshot, err := appBacktest.BuildDatasetSnapshot(providerID, []domainBacktest.InstrumentScope{scope}, sourceRange, candles)
	if err != nil {
		t.Fatalf("build immutable source dataset snapshot: %v", err)
	}

	input := trialStartTestInput()
	input.Dataset.ID = "m14-walk-forward-worker-" + experimentID
	input.Dataset.ProviderID = providerID
	input.Dataset.Fingerprint = snapshot.Fingerprint
	input.Scopes = []domainBacktest.InstrumentScope{scope}
	input.Range = sourceRange
	plan, err := domainExperiment.BuildPlan(trialStartTestDefinition(), input, []domainExperiment.ParameterGridDimension{
		{Name: "window", Values: []json.RawMessage{json.RawMessage("3")}},
		{Name: "threshold", Values: []json.RawMessage{json.RawMessage("1.0")}},
	}, int64(len(candles)), domainExperiment.DefaultResourceLimits())
	if err != nil {
		t.Fatalf("build immutable parent plan: %v", err)
	}

	now := time.Now().UTC().Truncate(time.Microsecond)
	plans, err := database.NewExperimentRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if err := plans.Create(ctx, experimentID, plan, now); err != nil {
		t.Fatalf("persist parent experiment plan: %v", err)
	}

	windowDuration := plan.BaseInput.Range.End.Sub(plan.BaseInput.Range.Start)
	schedule, err := domainExperiment.BuildWalkForwardSchedule(
		domainExperiment.WalkForwardIdentity{
			DatasetFingerprint:       plan.DatasetFingerprint,
			StrategyFingerprint:      "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
			EngineVersion:            plan.BaseInput.EngineVersion,
			MetricVersion:            "cip-metrics-v1",
			ExecutionCostFingerprint: "cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc",
		},
		plan.BaseInput.Range, plan.BaseInput.Scopes,
		domainExperiment.WalkForwardSpec{
			Mode:           domainExperiment.WalkForwardRolling,
			WindowDuration: windowDuration, StepDuration: windowDuration,
			Ratios:       domainExperiment.DefaultSplitRatios(),
			PurgeEmbargo: domainExperiment.PurgeEmbargoPolicy{PurgeDuration: time.Hour, EmbargoDuration: time.Hour},
		},
	)
	if err != nil {
		t.Fatalf("build canonical single-window schedule: %v", err)
	}
	if len(schedule.Windows) != 1 {
		t.Fatalf("walk-forward schedule windows = %d, want 1", len(schedule.Windows))
	}
	schedules, err := database.NewExperimentWalkForwardScheduleRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if created, err := schedules.Store(ctx, experimentID, schedule, now.Add(time.Minute)); err != nil || !created {
		t.Fatalf("persist walk-forward schedule = (%v, %v)", created, err)
	}

	window := schedule.Windows[0]
	windowPlan, err := domainExperiment.BuildWalkForwardWindowPlan(plan, window.Range)
	if err != nil {
		t.Fatalf("derive immutable window plan: %v", err)
	}
	windowTrial := windowPlan.Trials[0]
	executionFingerprint := testStartExecutionAssumptionsFingerprint(t, windowPlan.BaseInput)
	train := createTestStartSelectionEvidence(t, ctx, pool, experimentID, windowPlan,
		window.LeakageSafeSplit, windowTrial, domainExperiment.PartitionTrain, executionFingerprint, "a")
	validation := createTestStartSelectionEvidence(t, ctx, pool, experimentID, windowPlan,
		window.LeakageSafeSplit, windowTrial, domainExperiment.PartitionValidation, executionFingerprint, "b")
	makeEligible := func(evidence domainExperiment.PartitionSelectionEvidence, partition domainExperiment.PartitionName, sampleID string) domainExperiment.PartitionSelectionEvidence {
		var usable domainExperiment.LeakageSafePartition
		for _, candidate := range window.LeakageSafeSplit.Partitions {
			if candidate.Name == partition {
				usable = candidate
				break
			}
		}
		featureStart := usable.UsableRange.Start
		featureEnd := featureStart.Add(time.Minute)
		availableAt := featureEnd
		outcomeEnd := availableAt.Add(time.Minute)
		if usable.Name == "" || outcomeEnd.After(usable.UsableRange.End) {
			t.Fatalf("partition %s usable range cannot contain worker acceptance sample", partition)
		}
		validated, err := domainExperiment.ValidateSampleWindows(window.LeakageSafeSplit, []domainExperiment.SampleWindow{{
			SampleID: sampleID, Partition: partition,
			FeatureRange: domainExperiment.UTCInterval{Start: featureStart, End: featureEnd},
			AvailableAt:  availableAt,
			OutcomeRange: domainExperiment.UTCInterval{Start: availableAt, End: outcomeEnd},
		}})
		if err != nil {
			t.Fatalf("validate %s worker acceptance sample: %v", partition, err)
		}
		evidence.SampleValidation = validated
		evidence.Metrics.TradeCount = 1
		evidence.Metrics.TradeMetricsStatus = domainBacktest.MetricAvailable
		evidence.Metrics.ProfitFactorStatus = domainBacktest.MetricAvailable
		evidence.Metrics.ProfitFactor = "1"
		evidence.Metrics.NetExpectancyPerTrade = "0"
		evidence.Metrics.AverageRealizedR = "0"
		return evidence
	}
	train = makeEligible(train, domainExperiment.PartitionTrain, "walk-forward-train-"+experimentID)
	validation = makeEligible(validation, domainExperiment.PartitionValidation, "walk-forward-validation-"+experimentID)
	policy := domainExperiment.SelectionPolicy{
		ID: "managed-walk-forward-worker-acceptance", Version: 1,
		PrimaryMetric:   domainExperiment.SelectionMetricTotalReturnPercent,
		Direction:       domainExperiment.SelectionMaximize,
		MinTrainSamples: 1, MinValidationSamples: 1,
	}
	selection, err := domainExperiment.BuildWalkForwardWindowSelection(schedule, window.ID, plan, policy,
		[]domainExperiment.TrialSelectionEvidence{{
			TrialID: windowTrial.ID, Ordinal: windowTrial.Ordinal,
			ParameterFingerprint: windowTrial.ParameterFingerprint,
			Status:               domainExperiment.TrialSucceeded, Train: &train, Validation: &validation,
		}})
	if err != nil {
		t.Fatalf("build immutable per-window selection: %v", err)
	}
	selections, err := database.NewExperimentWalkForwardWindowSelectionRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if created, err := selections.Store(ctx, experimentID, schedule.Fingerprint, selection, now.Add(2*time.Minute)); err != nil || !created {
		t.Fatalf("persist per-window selection = (%v, %v)", created, err)
	}

	queue, err := jobs.NewRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	cancelUnrelatedQueuedJobs(t, ctx, pool, queue, experimentID)
	dispatch, err := NewWalkForwardWindowTestDispatchService(pool, jobs.DefaultMaxPendingJobs)
	if err != nil {
		t.Fatal(err)
	}
	dispatched, err := dispatch.DispatchAll(ctx, WalkForwardWindowTestDispatchRequest{
		ExperimentID: experimentID, ScheduleFingerprint: schedule.Fingerprint,
		CreatedAt: now.Add(-time.Minute), MaxAttempts: 2,
	})
	if err != nil {
		t.Fatalf("dispatch executable walk-forward window: %v", err)
	}
	if len(dispatched.Jobs) != 1 || len(dispatched.Executions) != 1 {
		t.Fatalf("dispatch jobs/executions = %d/%d, want 1/1", len(dispatched.Jobs), len(dispatched.Executions))
	}

	runRepository, err := database.NewBacktestRunRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	actualResolver, err := appBacktest.NewPostgresDatasetResolverWithConfig(pool,
		appBacktest.PostgresDatasetResolverConfig{MaxCandles: 50000})
	if err != nil {
		t.Fatal(err)
	}
	resolver := &walkForwardRetryAcceptanceResolver{delegate: actualResolver}
	strategies := appBacktest.NewStrategyExecutorRegistry()
	strategyExecutor := &experimentAcceptanceExecutor{}
	if err := strategies.Register(strategyExecutor); err != nil {
		t.Fatal(err)
	}
	pipeline, err := appBacktest.NewExecutionPipeline(runRepository, resolver, strategies)
	if err != nil {
		t.Fatal(err)
	}
	handler, err := NewPostgresManagedWalkForwardWindowTestHandler(pool, pipeline)
	if err != nil {
		t.Fatalf("create production PostgreSQL managed walk-forward handler: %v", err)
	}
	workerID := "m14-walk-forward-worker-retry-acceptance"
	supervisor, err := workersupervisor.New(queue, experimentAcceptanceUnusedExecutor{}, workersupervisor.Config{
		WorkerID: workerID, LeaseDuration: 6 * time.Second,
		HeartbeatInterval: time.Second, PollInterval: 10 * time.Millisecond, RetryDelay: 20 * time.Millisecond,
		ManagedHandlers: map[string]workersupervisor.ManagedJobHandler{
			WalkForwardWindowTestExecuteJobType: handler,
		},
	})
	if err != nil {
		t.Fatalf("create managed walk-forward worker supervisor: %v", err)
	}

	workerCtx, stopWorker := context.WithCancel(ctx)
	workerDone := make(chan error, 1)
	go func() { workerDone <- supervisor.Run(workerCtx) }()
	var terminal jobs.Job
	deadline := time.Now().Add(60 * time.Second)
	for time.Now().Before(deadline) {
		current, getErr := queue.Get(ctx, dispatched.Jobs[0].ID)
		if getErr == nil && (current.Status == "succeeded" || current.Status == "failed" || current.Status == "cancelled") {
			terminal = current
			break
		}
		select {
		case workerErr := <-workerDone:
			stopWorker()
			t.Fatalf("walk-forward supervisor stopped before terminal queue state: %v", workerErr)
		case <-time.After(25 * time.Millisecond):
		case <-ctx.Done():
			stopWorker()
			t.Fatalf("timed out waiting for walk-forward worker completion: %v", ctx.Err())
		}
	}
	stopWorker()
	select {
	case workerErr := <-workerDone:
		if workerErr != nil {
			t.Fatalf("walk-forward worker shutdown: %v", workerErr)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("walk-forward worker did not stop")
	}
	if terminal.ID == "" || terminal.Status != "succeeded" || terminal.Attempts != 2 {
		t.Fatalf("walk-forward queue terminal state = %+v, want succeeded on attempt 2", terminal)
	}
	if calls := resolver.calls.Load(); calls != 2 {
		t.Fatalf("walk-forward dataset resolver calls = %d, want 2", calls)
	}
	if calls := strategyExecutor.calls.Load(); calls != 1 {
		t.Fatalf("M13 strategy executions = %d, want 1 after retry reuses the same run", calls)
	}

	execution := dispatched.Executions[0]
	var eventCount, runningCount, distinctRunCount int
	if err := pool.QueryRow(ctx, `SELECT count(*), count(*) FILTER (WHERE event_type='running'),
		count(DISTINCT backtest_run_id)
		FROM cip.experiment_walk_forward_window_test_execution_events WHERE execution_id=$1`,
		execution.ID).Scan(&eventCount, &runningCount, &distinctRunCount); err != nil {
		t.Fatalf("inspect persisted walk-forward lifecycle chain: %v", err)
	}
	if eventCount != 3 || runningCount != 1 || distinctRunCount != 1 {
		t.Fatalf("walk-forward lifecycle events=%d running=%d distinct M13 runs=%d, want 3/1/1",
			eventCount, runningCount, distinctRunCount)
	}
	var terminalEvent string
	if err := pool.QueryRow(ctx, `SELECT event_type FROM cip.experiment_walk_forward_window_test_execution_events
		WHERE execution_id=$1 ORDER BY event_id DESC LIMIT 1`, execution.ID).Scan(&terminalEvent); err != nil {
		t.Fatal(err)
	}
	if terminalEvent != "succeeded" {
		t.Fatalf("walk-forward lifecycle terminal event = %q, want succeeded", terminalEvent)
	}
	var succeededRunID string
	if err := pool.QueryRow(ctx, `SELECT backtest_run_id FROM cip.experiment_walk_forward_window_test_execution_events
		WHERE execution_id=$1 AND event_type='succeeded' ORDER BY event_id DESC LIMIT 1`, execution.ID).Scan(&succeededRunID); err != nil {
		t.Fatalf("read successful M13 run binding: %v", err)
	}
	runManifest, err := runRepository.Get(ctx, succeededRunID)
	if err != nil || runManifest.Status != domainBacktest.BacktestRunSucceeded {
		t.Fatalf("M13 run manifest = (%+v, %v), want succeeded", runManifest, err)
	}
	resultRepository, err := database.NewBacktestResultRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := resultRepository.Get(ctx, runManifest.RunID); err != nil {
		t.Fatalf("read persisted M13 result after managed worker execution: %v", err)
	}
	evidenceRepository, err := database.NewExperimentWalkForwardWindowTestEvidenceRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	evidence, err := evidenceRepository.Get(ctx, execution.ID)
	if err != nil {
		t.Fatalf("read integrity-verified final window evidence: %v", err)
	}
	var evidenceManifest struct {
		DatasetFingerprint string `json:"dataset_fingerprint"`
		ResultFingerprint  string `json:"result_fingerprint"`
	}
	if err := json.Unmarshal(evidence.Payload, &evidenceManifest); err != nil {
		t.Fatalf("decode immutable final evidence manifest: %v", err)
	}
	if evidence.BacktestRunID != runManifest.RunID || evidenceManifest.DatasetFingerprint != execution.DatasetFingerprint ||
		evidence.InputFingerprint != execution.InputFingerprint || evidence.SelectionFingerprint != execution.SelectionFingerprint ||
		evidenceManifest.ResultFingerprint != evidence.ResultFingerprint {
		t.Fatalf("persisted evidence lost immutable M13/window binding: artifact=%+v manifest=%+v", evidence, evidenceManifest)
	}
}
