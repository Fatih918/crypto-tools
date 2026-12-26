package experiment

import (
	"context"
	"database/sql"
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
	selections               testExecutionSelectionReader
	experimentID             string
	artifactFingerprint      string
	selectedTrialID          string
	expectedRange            domainBacktest.EvaluationRange
	failFirst                bool
	failAlways               error
	blockUntilCancelled      bool
	blockFirstUntilCancelled bool
	started                  chan struct{}
	cancelled                chan struct{}
	failedOnce               atomic.Bool
	calls                    atomic.Int64
}

func (r *finalTestAcceptanceResolver) Resolve(ctx context.Context, manifest domainBacktest.BacktestRunManifest) (appBacktest.DatasetSnapshot, error) {
	call := r.calls.Add(1)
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
	if r.blockUntilCancelled || (r.blockFirstUntilCancelled && call == 1) {
		if r.started != nil && call == 1 {
			close(r.started)
		}
		<-ctx.Done()
		if r.cancelled != nil && call == 1 {
			close(r.cancelled)
		}
		return appBacktest.DatasetSnapshot{}, ctx.Err()
	}
	if r.failAlways != nil {
		return appBacktest.DatasetSnapshot{}, r.failAlways
	}
	if r.failFirst && r.failedOnce.CompareAndSwap(false, true) {
		return appBacktest.DatasetSnapshot{}, errors.New("temporary PostgreSQL dataset resolver outage")
	}
	return r.delegate.Resolve(ctx, manifest)
}

func TestManagedTestPartitionWorkerPostgresRetryAcceptance(t *testing.T) {
	runManagedTestPartitionWorkerPostgresAcceptance(t, "retry")
}

func TestManagedTestPartitionWorkerPostgresPermanentFailureAcceptance(t *testing.T) {
	runManagedTestPartitionWorkerPostgresAcceptance(t, "permanent")
}

func TestManagedTestPartitionWorkerPostgresCancellationAcceptance(t *testing.T) {
	runManagedTestPartitionWorkerPostgresAcceptance(t, "cancel")
}

func TestManagedTestPartitionWorkerPostgresCorruptFrozenSelectionIsolationAcceptance(t *testing.T) {
	runManagedTestPartitionWorkerPostgresAcceptance(t, "corrupt")
}

func TestManagedTestPartitionWorkerPostgresShutdownReclaimAcceptance(t *testing.T) {
	runManagedTestPartitionWorkerPostgresAcceptance(t, "shutdown-reclaim")
}

func runManagedTestPartitionWorkerPostgresAcceptance(t *testing.T, scenario string) {
	t.Helper()
	if scenario != "retry" && scenario != "permanent" && scenario != "cancel" && scenario != "corrupt" && scenario != "shutdown-reclaim" {
		t.Fatalf("unsupported final-test acceptance scenario %q", scenario)
	}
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
	maxAttempts := 2
	if scenario == "permanent" {
		maxAttempts = 1
	}
	job, err := queue.Enqueue(ctx, jobs.EnqueueRequest{
		JobType: TestPartitionExecuteJobType, SchemaVersion: TestPartitionExecuteJobSchema,
		Payload: map[string]any{
			"experiment_id": experimentID, "test_partition_execution_id": execution.ID,
		},
		CorrelationID:  experimentID,
		IdempotencyKey: "managed-final-test-worker-acceptance:" + experimentID + ":" + execution.ID,
		Priority:       32767, MaxAttempts: maxAttempts, AvailableAt: now.Add(-time.Minute),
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
		expectedRange: execution.Range, failFirst: scenario == "retry",
		blockUntilCancelled:      scenario == "cancel",
		blockFirstUntilCancelled: scenario == "shutdown-reclaim",
	}
	if scenario == "permanent" {
		observedResolver.failAlways = permanentTestPartitionJobError(
			"INJECTED_PERMANENT_RESOLVER_FAILURE", errors.New("permanent PostgreSQL dataset resolver failure"),
		)
	}
	if scenario == "cancel" || scenario == "shutdown-reclaim" {
		observedResolver.started = make(chan struct{})
	}
	if scenario == "shutdown-reclaim" {
		observedResolver.cancelled = make(chan struct{})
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
	if scenario == "corrupt" {
		// Simulate privileged/out-of-band storage corruption. The production
		// immutability trigger remains enabled outside this isolated transaction.
		tx, err := pool.Begin(ctx)
		if err != nil {
			t.Fatalf("begin corrupted frozen selection fixture: %v", err)
		}
		defer func() { _ = tx.Rollback(context.Background()) }()
		if _, err := tx.Exec(ctx, `ALTER TABLE cip.experiment_selection_artifacts
			DISABLE TRIGGER experiment_selection_artifacts_immutable`); err != nil {
			t.Fatalf("temporarily bypass immutable trigger for corruption fixture: %v", err)
		}
		if _, err := tx.Exec(ctx, `
			UPDATE cip.experiment_selection_artifacts
			SET artifact_payload = '{}'::jsonb
			WHERE experiment_id=$1 AND artifact_fingerprint=$2
		`, experimentID, artifact.Fingerprint); err != nil {
			t.Fatalf("corrupt frozen selection fixture: %v", err)
		}
		if _, err := tx.Exec(ctx, `ALTER TABLE cip.experiment_selection_artifacts
			ENABLE TRIGGER experiment_selection_artifacts_immutable`); err != nil {
			t.Fatalf("restore immutable trigger after corruption fixture: %v", err)
		}
		if err := tx.Commit(ctx); err != nil {
			t.Fatalf("commit corrupted frozen selection fixture: %v", err)
		}
		if err := handler.Start(ctx, job, workerID); err == nil {
			t.Fatal("managed final-test handler accepted a corrupted frozen selection artifact")
		}
		if calls := observedResolver.calls.Load(); calls != 0 {
			t.Fatalf("test dataset resolver calls after frozen-selection integrity failure = %d, want 0", calls)
		}
		if calls := strategyExecutor.calls.Load(); calls != 0 {
			t.Fatalf("test strategy executor calls after frozen-selection integrity failure = %d, want 0", calls)
		}
		var latestEvent string
		if err := pool.QueryRow(ctx, `
			SELECT event_type
			FROM cip.experiment_test_partition_execution_events
			WHERE test_partition_execution_id=$1
			ORDER BY event_id DESC LIMIT 1
		`, execution.ID).Scan(&latestEvent); err != nil {
			t.Fatalf("read lifecycle after frozen-selection integrity failure: %v", err)
		}
		if latestEvent != "queued" {
			t.Fatalf("test lifecycle advanced to %q after frozen-selection integrity failure, want queued", latestEvent)
		}
		return
	}
	leaseDuration := 6 * time.Second
	if scenario == "shutdown-reclaim" {
		leaseDuration = 3 * time.Second
	}
	supervisor, err := workersupervisor.New(queue, experimentAcceptanceUnusedExecutor{}, workersupervisor.Config{
		WorkerID: workerID, LeaseDuration: leaseDuration,
		HeartbeatInterval: time.Second, PollInterval: 10 * time.Millisecond, RetryDelay: 20 * time.Millisecond,
		ManagedHandlers: map[string]workersupervisor.ManagedJobHandler{TestPartitionExecuteJobType: handler},
	})
	if err != nil {
		t.Fatalf("create managed worker supervisor: %v", err)
	}

	workerCtx, stopWorker := context.WithCancel(ctx)
	workerDone := make(chan error, 1)
	go func() { workerDone <- supervisor.Run(workerCtx) }()
	if scenario == "shutdown-reclaim" {
		select {
		case <-observedResolver.started:
		case <-ctx.Done():
			stopWorker()
			t.Fatalf("first final-test resolver did not start: %v", ctx.Err())
		}
		firstStarted, ok := handler.getStarted(job.ID)
		if !ok || firstStarted.BacktestRunID == "" || firstStarted.Attempt != 1 {
			stopWorker()
			t.Fatalf("first worker did not bind the initial final-test run: %+v", firstStarted)
		}
		stopWorker()
		select {
		case workerErr := <-workerDone:
			if workerErr != nil {
				t.Fatalf("first worker shutdown: %v", workerErr)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("first worker did not stop after process cancellation")
		}
		select {
		case <-observedResolver.cancelled:
		case <-ctx.Done():
			t.Fatalf("first resolver did not observe shutdown cancellation: %v", ctx.Err())
		}
		abandoned, err := queue.Get(ctx, job.ID)
		if err != nil {
			t.Fatalf("read abandoned final-test job: %v", err)
		}
		if abandoned.Status != "running" || abandoned.Attempts != 1 {
			t.Fatalf("shutdown changed queue job to status:%s attempts:%d, want running/1 until lease expiry", abandoned.Status, abandoned.Attempts)
		}
		// The supervisor deliberately leaves the lease untouched on shutdown.
		// Wait beyond its maximum remaining lifetime before starting the reclaimer.
		time.Sleep(leaseDuration + time.Second)

		reclaimedHandler, err := NewPostgresManagedTestPartitionHandler(pool, pipeline)
		if err != nil {
			t.Fatalf("create reclaimed final-test handler: %v", err)
		}
		reclaimedWorkerID := workerID + "-reclaimer"
		reclaimer, err := workersupervisor.New(queue, experimentAcceptanceUnusedExecutor{}, workersupervisor.Config{
			WorkerID: reclaimedWorkerID, LeaseDuration: leaseDuration,
			HeartbeatInterval: time.Second, PollInterval: 10 * time.Millisecond, RetryDelay: 20 * time.Millisecond,
			ManagedHandlers: map[string]workersupervisor.ManagedJobHandler{TestPartitionExecuteJobType: reclaimedHandler},
		})
		if err != nil {
			t.Fatalf("create reclaiming worker supervisor: %v", err)
		}
		reclaimerCtx, stopReclaimer := context.WithCancel(ctx)
		reclaimerDone := make(chan error, 1)
		go func() { reclaimerDone <- reclaimer.Run(reclaimerCtx) }()
		var reclaimed jobs.Job
		reclaimDeadline := time.Now().Add(45 * time.Second)
		for time.Now().Before(reclaimDeadline) {
			current, getErr := queue.Get(ctx, job.ID)
			if getErr == nil && (current.Status == "succeeded" || current.Status == "failed" || current.Status == "cancelled") {
				reclaimed = current
				break
			}
			select {
			case workerErr := <-reclaimerDone:
				stopReclaimer()
				t.Fatalf("reclaiming worker stopped before final-test completion: %v", workerErr)
			case <-time.After(25 * time.Millisecond):
			case <-ctx.Done():
				stopReclaimer()
				t.Fatalf("timed out waiting for reclaimed final-test job: %v", ctx.Err())
			}
		}
		stopReclaimer()
		select {
		case workerErr := <-reclaimerDone:
			if workerErr != nil {
				t.Fatalf("reclaiming worker shutdown: %v", workerErr)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("reclaiming worker did not stop")
		}
		if reclaimed.ID == "" || reclaimed.Status != "succeeded" || reclaimed.Attempts != 2 {
			t.Fatalf("reclaimed final-test queue job = %+v, want succeeded on second attempt", reclaimed)
		}
		if calls := observedResolver.calls.Load(); calls != 2 {
			t.Fatalf("final-test resolver calls after shutdown/reclaim = %d, want 2", calls)
		}
		if calls := strategyExecutor.calls.Load(); calls != 1 {
			t.Fatalf("final-test strategy executions after shutdown/reclaim = %d, want 1", calls)
		}
		var eventType, eventRunID string
		var resultFingerprint sql.NullString
		if err := pool.QueryRow(ctx, `
			SELECT event_type, backtest_run_id, result_fingerprint
			FROM cip.experiment_test_partition_execution_events
			WHERE test_partition_execution_id=$1 ORDER BY event_id DESC LIMIT 1
		`, execution.ID).Scan(&eventType, &eventRunID, &resultFingerprint); err != nil {
			t.Fatalf("read reclaimed final-test lifecycle event: %v", err)
		}
		if eventType != "succeeded" || eventRunID != firstStarted.BacktestRunID ||
			!resultFingerprint.Valid || len(resultFingerprint.String) != 64 {
			t.Fatalf("reclaimed final-test lifecycle lost original run/result binding: type=%s run=%s fingerprint=%+v original_run=%s",
				eventType, eventRunID, resultFingerprint, firstStarted.BacktestRunID)
		}
		var runningEvents, totalEvents int
		if err := pool.QueryRow(ctx, `
			SELECT count(*), count(*) FILTER (WHERE event_type='running')
			FROM cip.experiment_test_partition_execution_events
			WHERE test_partition_execution_id=$1
		`, execution.ID).Scan(&totalEvents, &runningEvents); err != nil {
			t.Fatalf("count reclaimed final-test lifecycle events: %v", err)
		}
		if totalEvents != 3 || runningEvents != 1 {
			t.Fatalf("reclaimed final-test lifecycle events total=%d running=%d, want 3/1", totalEvents, runningEvents)
		}
		return
	}
	if scenario == "cancel" {
		select {
		case <-observedResolver.started:
			if err := queue.Cancel(ctx, job.ID); err != nil {
				stopWorker()
				t.Fatalf("request durable final-test cancellation: %v", err)
			}
		case <-ctx.Done():
			stopWorker()
			t.Fatalf("final-test resolver did not start before cancellation: %v", ctx.Err())
		}
	}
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
	wantQueueStatus := "succeeded"
	wantAttempts := 2
	wantResolverCalls := int64(2)
	wantStrategyCalls := int64(1)
	switch scenario {
	case "permanent":
		wantQueueStatus, wantAttempts = "failed", 1
		wantResolverCalls, wantStrategyCalls = 1, 0
	case "cancel":
		wantQueueStatus, wantAttempts = "cancelled", 1
		wantResolverCalls, wantStrategyCalls = 1, 0
	}
	if terminal.Status != wantQueueStatus || terminal.Attempts != wantAttempts {
		t.Fatalf("final-test queue job = status:%s attempts:%d, want %s after %d attempt(s)",
			terminal.Status, terminal.Attempts, wantQueueStatus, wantAttempts)
	}
	if calls := observedResolver.calls.Load(); calls != wantResolverCalls {
		t.Fatalf("test dataset resolver calls = %d, want %d", calls, wantResolverCalls)
	}
	if scenario == "retry" && !observedResolver.failedOnce.Load() {
		t.Fatal("transient resolver failure was not injected")
	}
	if calls := strategyExecutor.calls.Load(); calls != wantStrategyCalls {
		t.Fatalf("test strategy executor calls = %d, want %d", calls, wantStrategyCalls)
	}

	var eventType, eventRunID string
	var resultFingerprint sql.NullString
	if err := pool.QueryRow(ctx, `
		SELECT event_type, backtest_run_id, result_fingerprint
		FROM cip.experiment_test_partition_execution_events
		WHERE test_partition_execution_id=$1 ORDER BY event_id DESC LIMIT 1
	`, execution.ID).Scan(&eventType, &eventRunID, &resultFingerprint); err != nil {
		t.Fatalf("read final-test terminal lifecycle event: %v", err)
	}
	wantEventType := "succeeded"
	wantErrorCode := ""
	switch scenario {
	case "permanent":
		wantEventType, wantErrorCode = "failed", "INJECTED_PERMANENT_RESOLVER_FAILURE"
	case "cancel":
		wantEventType = "cancelled"
	}
	if eventType != wantEventType || eventRunID == "" {
		t.Fatalf("final-test lifecycle event = type:%s run:%s, want type:%s", eventType, eventRunID, wantEventType)
	}
	if eventType == "succeeded" {
		if !resultFingerprint.Valid || len(resultFingerprint.String) != 64 {
			t.Fatalf("successful final-test lifecycle fingerprint = %+v, want a SHA-256 value", resultFingerprint)
		}
	} else if resultFingerprint.Valid {
		t.Fatalf("non-success final-test event unexpectedly has result fingerprint %q", resultFingerprint.String)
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
	wantFailedEvents := 0
	if scenario == "permanent" {
		wantFailedEvents = 1
	}
	if failedEvents != wantFailedEvents {
		t.Fatalf("final-test failed lifecycle events = %d, want %d", failedEvents, wantFailedEvents)
	}
	if runningEvents != 1 {
		t.Fatalf("final-test running lifecycle events = %d, want one initial running attempt", runningEvents)
	}
	if wantErrorCode != "" {
		var persistedErrorCode string
		if err := pool.QueryRow(ctx, `
			SELECT COALESCE(error_code,'')
			FROM cip.experiment_test_partition_execution_events
			WHERE test_partition_execution_id=$1 ORDER BY event_id DESC LIMIT 1
		`, execution.ID).Scan(&persistedErrorCode); err != nil {
			t.Fatalf("read terminal final-test error code: %v", err)
		}
		if persistedErrorCode != wantErrorCode {
			t.Fatalf("final-test terminal error code = %q, want %q", persistedErrorCode, wantErrorCode)
		}
	}
	manifest, err := runRepository.Get(ctx, eventRunID)
	if err != nil {
		t.Fatalf("read persisted test M13 run: %v", err)
	}
	wantRunStatus := domainBacktest.BacktestRunSucceeded
	if scenario == "permanent" {
		wantRunStatus = domainBacktest.BacktestRunFailed
	} else if scenario == "cancel" {
		wantRunStatus = domainBacktest.BacktestRunCancelled
	}
	if manifest.Status != wantRunStatus || manifest.Input.Range != execution.Range ||
		manifest.Input.Dataset.Fingerprint != plan.DatasetFingerprint {
		t.Fatalf("persisted M13 run status/range = %q/%+v, want %q and frozen test range",
			manifest.Status, manifest.Input.Range, wantRunStatus)
	}
	if scenario == "retry" {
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
		if terminal.Result["result_fingerprint"] != resultFingerprint.String {
			t.Fatalf("queue result fingerprint %v does not match lifecycle fingerprint %s", terminal.Result["result_fingerprint"], resultFingerprint.String)
		}
	}
}
