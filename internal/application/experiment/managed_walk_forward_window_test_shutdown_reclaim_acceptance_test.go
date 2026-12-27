package experiment

import (
	"context"
	"encoding/json"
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

type walkForwardShutdownAcceptanceResolver struct {
	delegate interface {
		Resolve(context.Context, domainBacktest.BacktestRunManifest) (appBacktest.DatasetSnapshot, error)
	}
	started   chan struct{}
	cancelled chan struct{}
	calls     atomic.Int64
}

func (r *walkForwardShutdownAcceptanceResolver) Resolve(
	ctx context.Context, manifest domainBacktest.BacktestRunManifest,
) (appBacktest.DatasetSnapshot, error) {
	if r.calls.Add(1) == 1 {
		close(r.started)
		<-ctx.Done()
		close(r.cancelled)
		return appBacktest.DatasetSnapshot{}, ctx.Err()
	}
	return r.delegate.Resolve(ctx, manifest)
}

func TestManagedWalkForwardWindowTestWorkerPostgresShutdownReclaimAcceptance(t *testing.T) {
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
	input.Dataset.ID = "m14-walk-forward-shutdown-" + experimentID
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
		t.Fatalf("persist immutable parent plan: %v", err)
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
		t.Fatalf("build canonical walk-forward schedule: %v", err)
	}
	if len(schedule.Windows) != 1 {
		t.Fatalf("walk-forward schedule windows = %d, want 1", len(schedule.Windows))
	}
	schedules, err := database.NewExperimentWalkForwardScheduleRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if created, err := schedules.Store(ctx, experimentID, schedule, now.Add(time.Minute)); err != nil || !created {
		t.Fatalf("persist canonical walk-forward schedule = (%v, %v)", created, err)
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
			t.Fatalf("partition %s usable range cannot contain shutdown acceptance sample", partition)
		}
		validated, err := domainExperiment.ValidateSampleWindows(window.LeakageSafeSplit, []domainExperiment.SampleWindow{{
			SampleID: sampleID, Partition: partition,
			FeatureRange: domainExperiment.UTCInterval{Start: featureStart, End: featureEnd},
			AvailableAt:  availableAt,
			OutcomeRange: domainExperiment.UTCInterval{Start: availableAt, End: outcomeEnd},
		}})
		if err != nil {
			t.Fatalf("validate %s shutdown acceptance sample: %v", partition, err)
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
	train = makeEligible(train, domainExperiment.PartitionTrain, "walk-forward-shutdown-train-"+experimentID)
	validation = makeEligible(validation, domainExperiment.PartitionValidation, "walk-forward-shutdown-validation-"+experimentID)
	policy := domainExperiment.SelectionPolicy{
		ID: "managed-walk-forward-shutdown-acceptance", Version: 1,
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
		CreatedAt: now.Add(-time.Minute), Priority: 32767, MaxAttempts: 2,
	})
	if err != nil || len(dispatched.Jobs) != 1 || len(dispatched.Executions) != 1 {
		t.Fatalf("dispatch shutdown acceptance window = jobs:%d executions:%d err:%v, want 1/1", len(dispatched.Jobs), len(dispatched.Executions), err)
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
	resolver := &walkForwardShutdownAcceptanceResolver{
		delegate: actualResolver, started: make(chan struct{}), cancelled: make(chan struct{}),
	}
	strategies := appBacktest.NewStrategyExecutorRegistry()
	strategyExecutor := &experimentAcceptanceExecutor{}
	if err := strategies.Register(strategyExecutor); err != nil {
		t.Fatal(err)
	}
	pipeline, err := appBacktest.NewExecutionPipeline(runRepository, resolver, strategies)
	if err != nil {
		t.Fatal(err)
	}
	firstHandler, err := NewPostgresManagedWalkForwardWindowTestHandler(pool, pipeline)
	if err != nil {
		t.Fatalf("create first managed walk-forward handler: %v", err)
	}
	workerID := "m14-walk-forward-shutdown-worker"
	leaseDuration := 3 * time.Second
	firstSupervisor, err := workersupervisor.New(queue, experimentAcceptanceUnusedExecutor{}, workersupervisor.Config{
		WorkerID: workerID, LeaseDuration: leaseDuration,
		HeartbeatInterval: time.Second, PollInterval: 10 * time.Millisecond, RetryDelay: 20 * time.Millisecond,
		ManagedHandlers: map[string]workersupervisor.ManagedJobHandler{
			WalkForwardWindowTestExecuteJobType: firstHandler,
		},
	})
	if err != nil {
		t.Fatalf("create first walk-forward supervisor: %v", err)
	}
	firstWorkerCtx, stopFirstWorker := context.WithCancel(ctx)
	firstWorkerDone := make(chan error, 1)
	go func() { firstWorkerDone <- firstSupervisor.Run(firstWorkerCtx) }()
	select {
	case <-resolver.started:
	case <-ctx.Done():
		stopFirstWorker()
		t.Fatalf("first walk-forward resolver did not start: %v", ctx.Err())
	}
	firstStarted, ok := firstHandler.getStarted(dispatched.Jobs[0].ID)
	if !ok || firstStarted.BacktestRunID == "" || firstStarted.Attempt != 1 {
		stopFirstWorker()
		t.Fatalf("first worker did not bind the initial M13 run: %+v", firstStarted)
	}
	stopFirstWorker()
	select {
	case workerErr := <-firstWorkerDone:
		if workerErr != nil {
			t.Fatalf("first walk-forward worker shutdown: %v", workerErr)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("first walk-forward worker did not stop after process cancellation")
	}
	select {
	case <-resolver.cancelled:
	case <-ctx.Done():
		t.Fatalf("walk-forward resolver did not observe shutdown cancellation: %v", ctx.Err())
	}
	abandoned, err := queue.Get(ctx, dispatched.Jobs[0].ID)
	if err != nil {
		t.Fatalf("read abandoned walk-forward queue job: %v", err)
	}
	if abandoned.Status != "running" || abandoned.Attempts != 1 || abandoned.LeaseOwner != workerID {
		t.Fatalf("shutdown changed active queue state: %+v, want running/1 under original lease", abandoned)
	}
	time.Sleep(leaseDuration + time.Second)

	reclaimedHandler, err := NewPostgresManagedWalkForwardWindowTestHandler(pool, pipeline)
	if err != nil {
		t.Fatalf("create reclaimed managed walk-forward handler: %v", err)
	}
	reclaimedWorkerID := workerID + "-reclaimer"
	reclaimer, err := workersupervisor.New(queue, experimentAcceptanceUnusedExecutor{}, workersupervisor.Config{
		WorkerID: reclaimedWorkerID, LeaseDuration: leaseDuration,
		HeartbeatInterval: time.Second, PollInterval: 10 * time.Millisecond, RetryDelay: 20 * time.Millisecond,
		ManagedHandlers: map[string]workersupervisor.ManagedJobHandler{
			WalkForwardWindowTestExecuteJobType: reclaimedHandler,
		},
	})
	if err != nil {
		t.Fatalf("create walk-forward reclaim supervisor: %v", err)
	}
	reclaimerCtx, stopReclaimer := context.WithCancel(ctx)
	reclaimerDone := make(chan error, 1)
	go func() { reclaimerDone <- reclaimer.Run(reclaimerCtx) }()
	var terminal jobs.Job
	deadline := time.Now().Add(45 * time.Second)
	for time.Now().Before(deadline) {
		current, getErr := queue.Get(ctx, dispatched.Jobs[0].ID)
		if getErr == nil && (current.Status == "succeeded" || current.Status == "failed" || current.Status == "cancelled") {
			terminal = current
			break
		}
		select {
		case workerErr := <-reclaimerDone:
			stopReclaimer()
			t.Fatalf("reclaim supervisor stopped before terminal state: %v", workerErr)
		case <-time.After(25 * time.Millisecond):
		case <-ctx.Done():
			stopReclaimer()
			t.Fatalf("timed out waiting for reclaimed walk-forward job: %v", ctx.Err())
		}
	}
	stopReclaimer()
	select {
	case workerErr := <-reclaimerDone:
		if workerErr != nil {
			t.Fatalf("reclaim walk-forward worker shutdown: %v", workerErr)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("reclaim walk-forward worker did not stop")
	}
	if terminal.ID == "" || terminal.Status != "succeeded" || terminal.Attempts != 2 {
		t.Fatalf("reclaimed walk-forward queue job = %+v, want succeeded on attempt 2", terminal)
	}
	if calls := resolver.calls.Load(); calls != 2 {
		t.Fatalf("walk-forward resolver calls after shutdown/reclaim = %d, want 2", calls)
	}
	if calls := strategyExecutor.calls.Load(); calls != 1 {
		t.Fatalf("M13 strategy executions after shutdown/reclaim = %d, want 1", calls)
	}

	execution := dispatched.Executions[0]
	var eventCount, runningCount, distinctRunCount int
	if err := pool.QueryRow(ctx, `SELECT count(*), count(*) FILTER (WHERE event_type='running'),
		count(DISTINCT backtest_run_id)
		FROM cip.experiment_walk_forward_window_test_execution_events WHERE execution_id=$1`,
		execution.ID).Scan(&eventCount, &runningCount, &distinctRunCount); err != nil {
		t.Fatalf("inspect reclaimed lifecycle chain: %v", err)
	}
	if eventCount != 3 || runningCount != 1 || distinctRunCount != 1 {
		t.Fatalf("reclaimed lifecycle events=%d running=%d distinct M13 runs=%d, want 3/1/1",
			eventCount, runningCount, distinctRunCount)
	}
	var succeededRunID string
	if err := pool.QueryRow(ctx, `SELECT backtest_run_id FROM cip.experiment_walk_forward_window_test_execution_events
		WHERE execution_id=$1 AND event_type='succeeded' ORDER BY event_id DESC LIMIT 1`, execution.ID).Scan(&succeededRunID); err != nil {
		t.Fatalf("read reclaimed successful M13 run binding: %v", err)
	}
	if succeededRunID != firstStarted.BacktestRunID {
		t.Fatalf("reclaim changed M13 run ID from %s to %s", firstStarted.BacktestRunID, succeededRunID)
	}
	runManifest, err := runRepository.Get(ctx, succeededRunID)
	if err != nil || runManifest.Status != domainBacktest.BacktestRunSucceeded {
		t.Fatalf("reclaimed M13 run manifest = (%+v, %v), want succeeded", runManifest, err)
	}
	resultRepository, err := database.NewBacktestResultRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := resultRepository.Get(ctx, succeededRunID); err != nil {
		t.Fatalf("read reclaimed M13 result: %v", err)
	}
	evidenceRepository, err := database.NewExperimentWalkForwardWindowTestEvidenceRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	evidence, err := evidenceRepository.Get(ctx, execution.ID)
	if err != nil {
		t.Fatalf("read reclaimed immutable evidence: %v", err)
	}
	if evidence.BacktestRunID != succeededRunID || evidence.InputFingerprint != execution.InputFingerprint ||
		evidence.SelectionFingerprint != execution.SelectionFingerprint {
		t.Fatalf("reclaimed evidence lost original execution binding: %+v", evidence)
	}
	var resultEnvelopeCount int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM cip.backtest_run_results WHERE run_id=$1`, succeededRunID).Scan(&resultEnvelopeCount); err != nil {
		t.Fatal(err)
	}
	if resultEnvelopeCount != 1 {
		t.Fatalf("reclaimed M13 result envelopes = %d, want exactly 1", resultEnvelopeCount)
	}
}
