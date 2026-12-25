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

type finalTestAcceptanceResolver struct {
	delegate interface {
		Resolve(context.Context, domainBacktest.BacktestRunManifest) (appBacktest.DatasetSnapshot, error)
	}
	selections          testExecutionSelectionReader
	experimentID        string
	artifactFingerprint string
	selectedTrialID     string
	expectedRange       domainBacktest.EvaluationRange
	failFirst           bool
	failedOnce          atomic.Bool
	calls               atomic.Int64
}

func (r *finalTestAcceptanceResolver) Resolve(ctx context.Context, manifest domainBacktest.BacktestRunManifest) (appBacktest.DatasetSnapshot, error) {
	r.calls.Add(1)
	artifact, err := r.selections.Get(ctx, r.experimentID, r.artifactFingerprint)
	if err != nil {
		return appBacktest.DatasetSnapshot{}, err
	}
	if artifact.Fingerprint != r.artifactFingerprint || artifact.Selection.SelectedTrialID != r.selectedTrialID {
		return appBacktest.DatasetSnapshot{}, ErrInvalidTestPartitionManagedJob
	}
	if manifest.Input.Range != r.expectedRange {
		return appBacktest.DatasetSnapshot{}, ErrInvalidTestPartitionManagedJob
	}
	if r.failFirst && r.failedOnce.CompareAndSwap(false, true) {
		return appBacktest.DatasetSnapshot{}, errors.New("temporary PostgreSQL dataset resolver outage")
	}
	return r.delegate.Resolve(ctx, manifest)
}

func TestManagedTestPartitionWorkerPostgresRetryAcceptance(t *testing.T) {
	pool := openExperimentSubmissionDatabase(t)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	experimentID := submissionUUID(t)
	providerID, scope, sourceRange, candles := insertExperimentAcceptanceFixture(t, ctx, pool)
	snapshot, err := appBacktest.BuildDatasetSnapshot(providerID, []domainBacktest.InstrumentScope{scope}, sourceRange, candles)
	if err != nil {
		t.Fatalf("build source dataset snapshot: %v", err)
	}

	input := trialStartTestInput()
	input.Dataset.ID = "m14-final-test-worker-" + experimentID
	input.Dataset.ProviderID = providerID
	input.Dataset.Fingerprint = snapshot.Fingerprint
	input.Scopes = []domainBacktest.InstrumentScope{scope}
	input.Range = sourceRange
	plan, err := domainExperiment.BuildPlan(trialStartTestDefinition(), input, []domainExperiment.ParameterGridDimension{
		{Name: "window", Values: []json.RawMessage{json.RawMessage("3")}},
		{Name: "threshold", Values: []json.RawMessage{json.RawMessage("1.0")}},
	}, int64(len(candles)), domainExperiment.DefaultResourceLimits())
	if err != nil {
		t.Fatalf("build bounded experiment plan: %v", err)
	}

	now := time.Now().UTC().Truncate(time.Microsecond)
	sourceSplit, err := domainExperiment.BuildChronologicalSplit(
		plan.DatasetFingerprint, plan.BaseInput.Range, plan.BaseInput.Scopes, domainExperiment.DefaultSplitRatios(),
	)
	if err != nil {
		t.Fatalf("build chronological split: %v", err)
	}
	split, err := domainExperiment.ApplyPurgeEmbargo(sourceSplit, domainExperiment.PurgeEmbargoPolicy{
		PurgeDuration: time.Hour, EmbargoDuration: time.Hour,
	})
	if err != nil {
		t.Fatalf("apply purge and embargo: %v", err)
	}

	plans, err := database.NewExperimentRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if err := plans.Create(ctx, experimentID, plan, now); err != nil {
		t.Fatalf("persist immutable plan: %v", err)
	}
	trial := plan.Trials[0]
	executionFingerprint := testStartExecutionAssumptionsFingerprint(t, plan.BaseInput)
	train := createTestStartSelectionEvidence(t, ctx, pool, experimentID, plan, split, trial,
		domainExperiment.PartitionTrain, executionFingerprint, "a")
	validation := createTestStartSelectionEvidence(t, ctx, pool, experimentID, plan, split, trial,
		domainExperiment.PartitionValidation, executionFingerprint, "b")

	// This worker acceptance scenario needs an eligible frozen candidate.
	// The shared evidence fixture starts with empty sample provenance, so add
	// one deterministic, leakage-safe trade-backed sample to each partition.
	makeEligible := func(evidence domainExperiment.PartitionSelectionEvidence, partition domainExperiment.PartitionName, sampleID string) domainExperiment.PartitionSelectionEvidence {
		var usable domainExperiment.LeakageSafePartition
		for _, candidate := range split.Partitions {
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
			t.Fatalf("partition %s usable range cannot contain acceptance sample", partition)
		}
		validated, err := domainExperiment.ValidateSampleWindows(split, []domainExperiment.SampleWindow{{
			SampleID: sampleID, Partition: partition,
			FeatureRange: domainExperiment.UTCInterval{Start: featureStart, End: featureEnd},
			AvailableAt:  availableAt,
			OutcomeRange: domainExperiment.UTCInterval{Start: availableAt, End: outcomeEnd},
		}})
		if err != nil {
			t.Fatalf("validate %s acceptance sample: %v", partition, err)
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
	train = makeEligible(train, domainExperiment.PartitionTrain, "acceptance-train-"+experimentID)
	validation = makeEligible(validation, domainExperiment.PartitionValidation, "acceptance-validation-"+experimentID)

	policy := domainExperiment.SelectionPolicy{
		ID: "managed-final-test-worker-acceptance", Version: 1,
		PrimaryMetric:   domainExperiment.SelectionMetricTotalReturnPercent,
		Direction:       domainExperiment.SelectionMaximize,
		MinTrainSamples: 1, MinValidationSamples: 1,
	}
	artifact, err := domainExperiment.BuildSelectionArtifact(plan, split, policy, []domainExperiment.TrialSelectionEvidence{{
		TrialID: trial.ID, Ordinal: trial.Ordinal, ParameterFingerprint: trial.ParameterFingerprint,
		Status: domainExperiment.TrialSucceeded, Train: &train, Validation: &validation,
	}})
	if err != nil {
		t.Fatalf("build frozen selection artifact: %v", err)
	}
	selections, err := database.NewExperimentSelectionRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if created, err := selections.Store(ctx, experimentID, artifact, now.Add(time.Minute)); err != nil || !created {
		t.Fatalf("persist frozen selection artifact = (%v, %v)", created, err)
	}
	if _, err := selections.Get(ctx, experimentID, artifact.Fingerprint); err != nil {
		t.Fatalf("integrity-read frozen selection artifact before test identity creation: %v", err)
	}

	executionService, err := NewTestPartitionExecutionService(pool)
	if err != nil {
		t.Fatal(err)
	}
	execution, created, err := executionService.Create(ctx, TestPartitionExecutionRequest{
		ExperimentID: experimentID, ArtifactFingerprint: artifact.Fingerprint, CreatedAt: now.Add(-time.Minute),
	})
	if err != nil || !created {
		t.Fatalf("persist frozen test execution = (created=%v, err=%v)", created, err)
	}
	persistedExecution, err := executionService.Get(ctx, experimentID, execution.ID)
	if err != nil {
		t.Fatalf("integrity-read frozen test execution: %v", err)
	}
	if persistedExecution.SelectionArtifactFingerprint != artifact.Fingerprint ||
		persistedExecution.SelectedTrialID != trial.ID {
		t.Fatalf("test execution lost frozen selection binding: %+v", persistedExecution)
	}

	queue, err := jobs.NewRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	cancelUnrelatedQueuedJobs(t, ctx, pool, queue, experimentID)
	job, err := queue.Enqueue(ctx, jobs.EnqueueRequest{
		JobType: TestPartitionExecuteJobType, SchemaVersion: TestPartitionExecuteJobSchema,
		Payload: map[string]any{
			"experiment_id": experimentID, "test_partition_execution_id": execution.ID,
		},
		CorrelationID:  experimentID,
		IdempotencyKey: "managed-final-test-worker-acceptance:" + experimentID + ":" + execution.ID,
		Priority:       32767, MaxAttempts: 2, AvailableAt: now.Add(-time.Minute),
	})
	if err != nil {
		t.Fatalf("enqueue reference-only final-test job: %v", err)
	}

	runRepository, err := database.NewBacktestRunRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	actualResolver, err := appBacktest.NewPostgresDatasetResolverWithConfig(pool, appBacktest.PostgresDatasetResolverConfig{MaxCandles: 50000})
	if err != nil {
		t.Fatal(err)
	}
	observedResolver := &finalTestAcceptanceResolver{
		delegate: actualResolver, selections: selections, experimentID: experimentID,
		artifactFingerprint: artifact.Fingerprint, selectedTrialID: trial.ID,
		expectedRange: execution.Range, failFirst: true,
	}
	strategies := appBacktest.NewStrategyExecutorRegistry()
	strategyExecutor := &experimentAcceptanceExecutor{}
	if err := strategies.Register(strategyExecutor); err != nil {
		t.Fatal(err)
	}
	pipeline, err := appBacktest.NewExecutionPipeline(runRepository, observedResolver, strategies)
	if err != nil {
		t.Fatal(err)
	}
	handler, err := NewPostgresManagedTestPartitionHandler(pool, pipeline)
	if err != nil {
		t.Fatalf("create PostgreSQL managed final-test handler: %v", err)
	}
	workerID := "m14-final-test-worker-acceptance"
	supervisor, err := workersupervisor.New(queue, experimentAcceptanceUnusedExecutor{}, workersupervisor.Config{
		WorkerID: workerID, LeaseDuration: 6 * time.Second,
		HeartbeatInterval: time.Second, PollInterval: 10 * time.Millisecond, RetryDelay: 20 * time.Millisecond,
		ManagedHandlers: map[string]workersupervisor.ManagedJobHandler{TestPartitionExecuteJobType: handler},
	})
	if err != nil {
		t.Fatalf("create managed worker supervisor: %v", err)
	}

	workerCtx, stopWorker := context.WithCancel(ctx)
	workerDone := make(chan error, 1)
	go func() { workerDone <- supervisor.Run(workerCtx) }()
	var terminal jobs.Job
	deadline := time.Now().Add(45 * time.Second)
	for time.Now().Before(deadline) {
		current, getErr := queue.Get(ctx, job.ID)
		if getErr == nil && (current.Status == "succeeded" || current.Status == "failed" || current.Status == "cancelled") {
			terminal = current
			break
		}
		select {
		case workerErr := <-workerDone:
			stopWorker()
			t.Fatalf("worker stopped before final-test job finalized: %v", workerErr)
		case <-time.After(25 * time.Millisecond):
		case <-ctx.Done():
			stopWorker()
			t.Fatalf("timed out waiting for final-test job: %v", ctx.Err())
		}
	}
	stopWorker()
	select {
	case workerErr := <-workerDone:
		if workerErr != nil {
			t.Fatalf("managed worker shutdown: %v", workerErr)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("managed worker did not stop after cancellation")
	}
	if terminal.ID == "" {
		t.Fatal("final-test job did not reach a terminal queue state")
	}
	if terminal.Status != "succeeded" || terminal.Attempts != 2 {
		t.Fatalf("final-test queue job = status:%s attempts:%d, want succeeded after one retry", terminal.Status, terminal.Attempts)
	}
	if calls := observedResolver.calls.Load(); calls != 2 {
		t.Fatalf("test dataset resolver calls = %d, want two calls across the initial attempt and retry", calls)
	}
	if !observedResolver.failedOnce.Load() {
		t.Fatal("transient resolver failure was not injected")
	}
	if calls := strategyExecutor.calls.Load(); calls != 1 {
		t.Fatalf("test strategy executor calls = %d, want exactly one", calls)
	}

	var eventType, eventRunID, resultFingerprint string
	if err := pool.QueryRow(ctx, `
		SELECT event_type, backtest_run_id, result_fingerprint
		FROM cip.experiment_test_partition_execution_events
		WHERE test_partition_execution_id=$1 ORDER BY event_id DESC LIMIT 1
	`, execution.ID).Scan(&eventType, &eventRunID, &resultFingerprint); err != nil {
		t.Fatalf("read final-test terminal lifecycle event: %v", err)
	}
	if eventType != "succeeded" || eventRunID == "" || len(resultFingerprint) != 64 {
		t.Fatalf("final-test lifecycle event = type:%s run:%s fingerprint:%q", eventType, eventRunID, resultFingerprint)
	}
	var failedEvents, runningEvents int
	if err := pool.QueryRow(ctx, `
		SELECT count(*) FILTER (WHERE event_type='failed'),
		       count(*) FILTER (WHERE event_type='running')
		FROM cip.experiment_test_partition_execution_events
		WHERE test_partition_execution_id=$1
	`, execution.ID).Scan(&failedEvents, &runningEvents); err != nil {
		t.Fatalf("count final-test lifecycle events: %v", err)
	}
	if failedEvents != 0 {
		t.Fatalf("retryable final-test terminal failure events = %d, want none", failedEvents)
	}
	if runningEvents != 1 {
		t.Fatalf("final-test running lifecycle events = %d, want one preserved running attempt across retry", runningEvents)
	}
	manifest, err := runRepository.Get(ctx, eventRunID)
	if err != nil {
		t.Fatalf("read persisted test M13 run: %v", err)
	}
	if manifest.Status != domainBacktest.BacktestRunSucceeded || manifest.Input.Range != execution.Range ||
		manifest.Input.Dataset.Fingerprint != plan.DatasetFingerprint {
		t.Fatalf("persisted M13 run does not match frozen test range: %+v", manifest)
	}
	results, err := database.NewBacktestResultRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	simulation, _, err := results.Get(ctx, eventRunID)
	if err != nil {
		t.Fatalf("integrity-read persisted final-test result: %v", err)
	}
	if simulation.RunID != eventRunID || simulation.DatasetFingerprint != plan.DatasetFingerprint {
		t.Fatalf("persisted final-test simulation lost run/dataset identity: %+v", simulation)
	}
	if terminal.Result["result_fingerprint"] != resultFingerprint {
		t.Fatalf("queue result fingerprint %v does not match lifecycle fingerprint %s", terminal.Result["result_fingerprint"], resultFingerprint)
	}
}
