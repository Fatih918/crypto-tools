package experiment

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	domainBacktest "github.com/Fatih918/crypto-tools/internal/backtest"
	domainExperiment "github.com/Fatih918/crypto-tools/internal/experiment"
	"github.com/Fatih918/crypto-tools/internal/jobs"
	"github.com/Fatih918/crypto-tools/internal/platform/database"
)

func TestWalkForwardWindowTestDispatchPostgresAcceptanceIsAtomicAndIdempotent(t *testing.T) {
	pool := openExperimentSubmissionDatabase(t)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	experimentID := submissionUUID(t)
	input := trialStartTestInput()
	input.Dataset.ID = "m14-walk-forward-dispatch-" + experimentID
	windowDuration := input.Range.End.Sub(input.Range.Start)
	input.Range.End = input.Range.End.Add(2 * windowDuration)
	plan, err := domainExperiment.BuildPlan(trialStartTestDefinition(), input, []domainExperiment.ParameterGridDimension{
		{Name: "window", Values: []json.RawMessage{json.RawMessage("3")}},
		{Name: "threshold", Values: []json.RawMessage{json.RawMessage("1.0")}},
	}, 100, domainExperiment.DefaultResourceLimits())
	if err != nil {
		t.Fatalf("build immutable experiment plan: %v", err)
	}
	now := time.Now().UTC().Truncate(time.Microsecond)
	plans, err := database.NewExperimentRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if err := plans.Create(ctx, experimentID, plan, now); err != nil {
		t.Fatalf("persist immutable plan: %v", err)
	}

	extendedRange := plan.BaseInput.Range
	schedule, err := domainExperiment.BuildWalkForwardSchedule(
		domainExperiment.WalkForwardIdentity{
			DatasetFingerprint: plan.DatasetFingerprint, StrategyFingerprint: strings.Repeat("b", 64),
			EngineVersion: plan.BaseInput.EngineVersion, MetricVersion: "cip-metrics-v1",
			ExecutionCostFingerprint: strings.Repeat("c", 64),
		},
		extendedRange, plan.BaseInput.Scopes,
		domainExperiment.WalkForwardSpec{
			Mode: domainExperiment.WalkForwardRolling, WindowDuration: windowDuration, StepDuration: windowDuration,
			Ratios:       domainExperiment.DefaultSplitRatios(),
			PurgeEmbargo: domainExperiment.PurgeEmbargoPolicy{PurgeDuration: time.Hour, EmbargoDuration: time.Hour},
		},
	)
	if err != nil {
		t.Fatalf("build two-window schedule: %v", err)
	}
	if len(schedule.Windows) != 3 {
		t.Fatalf("schedule windows = %d, want 3", len(schedule.Windows))
	}
	schedules, err := database.NewExperimentWalkForwardScheduleRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if created, err := schedules.Store(ctx, experimentID, schedule, now.Add(time.Minute)); err != nil || !created {
		t.Fatalf("persist schedule = (%v, %v), want (true, nil)", created, err)
	}

	policy := domainExperiment.SelectionPolicy{
		ID: "walk-forward-dispatch-acceptance", Version: 1,
		PrimaryMetric:   domainExperiment.SelectionMetricTotalReturnPercent,
		Direction:       domainExperiment.SelectionMaximize,
		MinTrainSamples: 1, MinValidationSamples: 1,
	}
	executionFingerprint := testStartExecutionAssumptionsFingerprint(t, plan.BaseInput)
	selections, err := database.NewExperimentWalkForwardWindowSelectionRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	for index, window := range schedule.Windows {
		suffix := string(rune('a' + index))
		evidenceExperimentID := experimentID + "-window-" + suffix
		windowPlan, err := domainExperiment.BuildWalkForwardWindowPlan(plan, window.Range)
		if err != nil {
			t.Fatalf("derive plan for window %d: %v", index, err)
		}
		windowTrial := windowPlan.Trials[0]
		train := createTestStartSelectionEvidence(t, ctx, pool, evidenceExperimentID, windowPlan, window.LeakageSafeSplit,
			windowTrial, domainExperiment.PartitionTrain, executionFingerprint, suffix)
		validation := createTestStartSelectionEvidence(t, ctx, pool, evidenceExperimentID, windowPlan, window.LeakageSafeSplit,
			windowTrial, domainExperiment.PartitionValidation, executionFingerprint, suffix)
		candidates := []domainExperiment.TrialSelectionEvidence{{
			TrialID: windowTrial.ID, Ordinal: windowTrial.Ordinal, ParameterFingerprint: windowTrial.ParameterFingerprint,
			Status: domainExperiment.TrialSucceeded, Train: &train, Validation: &validation,
		}}
		artifact, err := domainExperiment.BuildWalkForwardWindowSelection(schedule, window.ID, plan, policy, candidates)
		if err != nil {
			t.Fatalf("build selection for window %d: %v", index, err)
		}
		if created, err := selections.Store(ctx, experimentID, schedule.Fingerprint, artifact, now.Add(time.Duration(index+2)*time.Minute)); err != nil || !created {
			t.Fatalf("persist selection for window %d = (%v, %v)", index, created, err)
		}
	}

	queue, err := jobs.NewRepositoryWithConfig(pool, jobs.RepositoryConfig{MaxPendingJobs: 1000})
	if err != nil {
		t.Fatal(err)
	}
	cancelUnrelatedQueuedJobs(t, ctx, pool, queue, experimentID)
	request := WalkForwardWindowTestDispatchRequest{
		ExperimentID: experimentID, ScheduleFingerprint: schedule.Fingerprint,
		CreatedAt: now.Add(5 * time.Minute), MaxAttempts: 3,
	}
	limitedDispatch, err := NewWalkForwardWindowTestDispatchService(pool, 2)
	if err != nil {
		t.Fatalf("initialize capacity-limited dispatch service: %v", err)
	}
	if _, err := limitedDispatch.DispatchAll(ctx, request); err == nil {
		t.Fatal("dispatch admitted three windows when pending queue capacity was two")
	}
	var rolledBackExecutions, rolledBackJobs, rolledBackEvents int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM cip.experiment_walk_forward_window_test_executions WHERE experiment_id=$1`, experimentID).Scan(&rolledBackExecutions); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM cip.compute_jobs WHERE job_type=$1 AND correlation_id=$2`,
		WalkForwardWindowTestExecuteJobType, experimentID).Scan(&rolledBackJobs); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM cip.experiment_walk_forward_window_test_execution_events e
		JOIN cip.experiment_walk_forward_window_test_executions x USING (execution_id)
		WHERE x.experiment_id=$1`, experimentID).Scan(&rolledBackEvents); err != nil {
		t.Fatal(err)
	}
	if rolledBackExecutions != 0 || rolledBackJobs != 0 || rolledBackEvents != 0 {
		t.Fatalf("capacity rejection left execution/job/event rows = %d/%d/%d, want 0/0/0",
			rolledBackExecutions, rolledBackJobs, rolledBackEvents)
	}
	dispatch, err := NewWalkForwardWindowTestDispatchService(pool, 1000)
	if err != nil {
		t.Fatalf("initialize dispatch service: %v", err)
	}
	first, err := dispatch.DispatchAll(ctx, request)
	if err != nil {
		t.Fatalf("dispatch all executable windows: %v", err)
	}
	if len(first.Executions) != 3 || len(first.Jobs) != 3 {
		t.Fatalf("dispatch produced executions/jobs = %d/%d, want 3/3", len(first.Executions), len(first.Jobs))
	}
	for index, execution := range first.Executions {
		if execution.SelectedTrialID != plan.Trials[0].ID {
			t.Fatalf("window execution %d did not map selected candidate to parent trial identity: %s", index, execution.SelectedTrialID)
		}
	}
	for index, job := range first.Jobs {
		ref, err := ParseWalkForwardWindowTestJob(job)
		if err != nil {
			t.Fatalf("parse reference-only job %d: %v", index, err)
		}
		if ref.ExperimentID != experimentID || ref.ScheduleFingerprint != schedule.Fingerprint ||
			ref.ExecutionID != first.Executions[index].ID || len(job.Payload) != 3 {
			t.Fatalf("job %d does not match immutable execution reference: %+v", index, job)
		}
	}
	second, err := dispatch.DispatchAll(ctx, request)
	if err != nil {
		t.Fatalf("replay identical dispatch: %v", err)
	}
	if len(second.Executions) != 3 || len(second.Jobs) != 3 {
		t.Fatalf("replayed dispatch produced executions/jobs = %d/%d, want 3/3", len(second.Executions), len(second.Jobs))
	}
	for index := range first.Jobs {
		if second.Jobs[index].ID != first.Jobs[index].ID ||
			second.Executions[index].ID != first.Executions[index].ID {
			t.Fatalf("dispatch replay changed job/execution identity at index %d", index)
		}
	}

	// A conflicting idempotent queue reference must reject the entire replay.
	originalPayload, err := json.Marshal(first.Jobs[0].Payload)
	if err != nil {
		t.Fatalf("encode original reference-only queue payload: %v", err)
	}
	conflictingPayload := map[string]any{
		"experiment_id": experimentID, "schedule_fingerprint": schedule.Fingerprint,
		"execution_id": "walk_forward_test_" + strings.Repeat("f", 64),
	}
	encodedConflict, err := json.Marshal(conflictingPayload)
	if err != nil {
		t.Fatalf("encode conflicting queue payload: %v", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE cip.compute_jobs SET payload=$2::jsonb WHERE id=$1`, first.Jobs[0].ID, string(encodedConflict)); err != nil {
		t.Fatalf("inject conflicting idempotent queue payload: %v", err)
	}
	_, conflictErr := dispatch.DispatchAll(ctx, request)
	if _, err := pool.Exec(ctx, `UPDATE cip.compute_jobs SET payload=$2::jsonb WHERE id=$1`, first.Jobs[0].ID, string(originalPayload)); err != nil {
		t.Fatalf("restore original idempotent queue payload: %v", err)
	}
	if !errors.Is(conflictErr, ErrInvalidWalkForwardWindowTestDispatch) {
		t.Fatalf("conflicting idempotent queue reference error = %v, want ErrInvalidWalkForwardWindowTestDispatch", conflictErr)
	}

	var executionCount, queuedEventCount, jobCount int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM cip.experiment_walk_forward_window_test_executions WHERE experiment_id=$1`, experimentID).Scan(&executionCount); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM cip.experiment_walk_forward_window_test_execution_events e
		JOIN cip.experiment_walk_forward_window_test_executions x USING (execution_id)
		WHERE x.experiment_id=$1 AND e.event_type='queued'`, experimentID).Scan(&queuedEventCount); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM cip.compute_jobs
		WHERE job_type=$1 AND correlation_id=$2 AND status IN ('queued','running')`,
		WalkForwardWindowTestExecuteJobType, experimentID).Scan(&jobCount); err != nil {
		t.Fatal(err)
	}
	if executionCount != 3 || queuedEventCount != 3 || jobCount != 3 {
		t.Fatalf("durable dispatch counts execution/queued-event/job = %d/%d/%d, want 3/3/3", executionCount, queuedEventCount, jobCount)
	}

	workerID := "walk-forward-window-acceptance-worker"
	retryWorkerID := "walk-forward-window-acceptance-retry-worker"
	claimedJob := first.Jobs[0]
	if _, err := pool.Exec(ctx, `UPDATE cip.compute_jobs SET priority=32767, available_at=NOW() WHERE id=$1`, claimedJob.ID); err != nil {
		t.Fatalf("prioritize acceptance queue job: %v", err)
	}
	firstClaim, err := queue.Claim(ctx, jobs.ClaimOptions{WorkerID: workerID, LeaseDuration: time.Minute})
	if err != nil || firstClaim.ID != claimedJob.ID {
		t.Fatalf("claim first walk-forward job = (%+v, %v), want %s", firstClaim, err, claimedJob.ID)
	}
	startService, err := NewWalkForwardWindowTestStartService(pool)
	if err != nil {
		t.Fatalf("initialize walk-forward start service: %v", err)
	}
	startedAt := now.Add(6 * time.Minute)
	started, err := startService.Start(ctx, WalkForwardWindowTestStartRequest{
		ExperimentID: experimentID, ScheduleFingerprint: schedule.Fingerprint,
		ExecutionID: first.Executions[0].ID, JobID: claimedJob.ID, WorkerID: workerID, StartedAt: startedAt,
	})
	if err != nil {
		t.Fatalf("start immutable M13 window test: %v", err)
	}
	if started.Attempt != 1 || started.BacktestRunID == "" || started.ReusedExistingRun ||
		started.SelectedTrialID != plan.Trials[0].ID || started.InputFingerprint != first.Executions[0].InputFingerprint {
		t.Fatalf("unexpected initial window test start result: %+v", started)
	}
	finalization, err := NewWalkForwardWindowTestFinalizationService(pool)
	if err != nil {
		t.Fatalf("initialize walk-forward finalization service: %v", err)
	}
	retryStatus, err := finalization.FinalizeFailure(ctx, WalkForwardWindowTestFailureRequest{
		ExperimentID: experimentID, ScheduleFingerprint: schedule.Fingerprint,
		ExecutionID: first.Executions[0].ID, WindowID: first.Executions[0].WindowID,
		SelectionFingerprint: started.SelectionFingerprint, InputFingerprint: started.InputFingerprint,
		Attempt: started.Attempt, BacktestRunID: started.BacktestRunID,
		JobID: claimedJob.ID, WorkerID: workerID, OccurredAt: startedAt.Add(time.Minute),
		Failure:    jobs.JobError{Code: "TRANSIENT_WORKER_ERROR", Message: "temporary acceptance interruption", Retryable: true},
		RetryDelay: time.Second,
	})
	if err != nil || retryStatus != "queued" {
		t.Fatalf("transient failure finalization = (%q, %v), want queued", retryStatus, err)
	}
	time.Sleep(1100 * time.Millisecond)
	retryClaim, err := queue.Claim(ctx, jobs.ClaimOptions{WorkerID: retryWorkerID, LeaseDuration: time.Minute})
	if err != nil || retryClaim.ID != claimedJob.ID {
		t.Fatalf("reclaim walk-forward job after retry delay = (%+v, %v), want %s", retryClaim, err, claimedJob.ID)
	}
	retried, err := startService.Start(ctx, WalkForwardWindowTestStartRequest{
		ExperimentID: experimentID, ScheduleFingerprint: schedule.Fingerprint,
		ExecutionID: first.Executions[0].ID, JobID: claimedJob.ID, WorkerID: retryWorkerID,
		StartedAt: startedAt.Add(2 * time.Minute),
	})
	if err != nil {
		t.Fatalf("retry start after lease reclaim: %v", err)
	}
	if !retried.ReusedExistingRun || retried.BacktestRunID != started.BacktestRunID ||
		retried.Attempt != started.Attempt || retried.InputFingerprint != started.InputFingerprint {
		t.Fatalf("lease reclaim did not reuse original M13 run: first=%+v retry=%+v", started, retried)
	}
	if err := queue.Cancel(ctx, claimedJob.ID); err != nil {
		t.Fatalf("request cancellation for running window test: %v", err)
	}
	if nextStatus, err := finalization.FinalizeFailure(ctx, WalkForwardWindowTestFailureRequest{
		ExperimentID: experimentID, ScheduleFingerprint: schedule.Fingerprint,
		ExecutionID: first.Executions[0].ID, WindowID: first.Executions[0].WindowID,
		SelectionFingerprint: started.SelectionFingerprint, InputFingerprint: started.InputFingerprint,
		Attempt: started.Attempt, BacktestRunID: started.BacktestRunID,
		JobID: claimedJob.ID, WorkerID: retryWorkerID, OccurredAt: startedAt.Add(3 * time.Minute),
		Failure: jobs.JobError{Code: "CANCELLED", Message: "acceptance cancellation", Retryable: false},
	}); err != nil {
		t.Fatalf("atomically finalize cancellation: %v", err)
	} else if nextStatus != "cancelled" {
		t.Fatalf("cancellation finalizer status = %q, want cancelled", nextStatus)
	}
	var queueStatus, runStatus, lifecycleStatus string
	if err := pool.QueryRow(ctx, `SELECT status FROM cip.compute_jobs WHERE id=$1`, claimedJob.ID).Scan(&queueStatus); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT status FROM cip.backtest_run_events WHERE run_id=$1 ORDER BY event_id DESC LIMIT 1`, started.BacktestRunID).Scan(&runStatus); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT event_type FROM cip.experiment_walk_forward_window_test_execution_events
		WHERE execution_id=$1 ORDER BY event_id DESC LIMIT 1`, first.Executions[0].ID).Scan(&lifecycleStatus); err != nil {
		t.Fatal(err)
	}
	if queueStatus != "cancelled" || runStatus != string(domainBacktest.BacktestRunCancelled) || lifecycleStatus != "cancelled" {
		t.Fatalf("cancellation terminal states queue/run/lifecycle = %s/%s/%s", queueStatus, runStatus, lifecycleStatus)
	}

	// Exercise the successful terminal path with the second scheduled window.
	successJob := first.Jobs[1]
	successWorkerID := "walk-forward-window-success-worker"
	if _, err := pool.Exec(ctx, `UPDATE cip.compute_jobs SET priority=32767, available_at=NOW() WHERE id=$1 AND status='queued'`, successJob.ID); err != nil {
		t.Fatalf("make second window job claimable: %v", err)
	}
	successClaim, err := queue.Claim(ctx, jobs.ClaimOptions{WorkerID: successWorkerID, LeaseDuration: time.Minute})
	if err != nil || successClaim.ID != successJob.ID {
		t.Fatalf("claim second window job = (%+v, %v), want %s", successClaim, err, successJob.ID)
	}
	successStartedAt := now.Add(7 * time.Minute)
	successStart, err := startService.Start(ctx, WalkForwardWindowTestStartRequest{
		ExperimentID: experimentID, ScheduleFingerprint: schedule.Fingerprint,
		ExecutionID: first.Executions[1].ID, JobID: successJob.ID,
		WorkerID: successWorkerID, StartedAt: successStartedAt,
	})
	if err != nil {
		t.Fatalf("start second window M13 execution: %v", err)
	}
	testRange := first.Executions[1].TestRange
	simulation := domainBacktest.PortfolioSimulationResult{
		RunID: successStart.BacktestRunID, DatasetFingerprint: first.Executions[1].DatasetFingerprint,
		TradingCosts: domainBacktest.DefaultTradingCostPolicy(),
		CarryCosts:   domainBacktest.DefaultCarryCostPolicy(),
		Trades:       []domainBacktest.TradeRecord{},
		CarryRecords: []domainBacktest.PortfolioCarryRecord{},
		Rejections:   []domainBacktest.PortfolioOrderRejection{},
		Equity: []domainBacktest.PortfolioEquityPoint{
			{At: testRange.Start, Cash: plan.BaseInput.Portfolio.InitialCash, Equity: plan.BaseInput.Portfolio.InitialCash, OpenPositions: 0},
			{At: testRange.End, Cash: plan.BaseInput.Portfolio.InitialCash, Equity: plan.BaseInput.Portfolio.InitialCash, OpenPositions: 0},
		},
	}
	metrics, err := domainBacktest.CalculatePerformanceMetrics(domainBacktest.PerformanceMetricsRequest{
		Policy:          domainBacktest.DefaultPerformancePolicy(),
		InitialEquity:   plan.BaseInput.Portfolio.InitialCash,
		EvaluationStart: testRange.Start, EvaluationEnd: testRange.End,
		Simulation: simulation,
	})
	if err != nil {
		t.Fatalf("calculate second window metrics: %v", err)
	}
	finishedAt := successStartedAt.Add(time.Minute)
	// Simulate lease ownership moving to another worker. The stale owner must
	// not be able to commit M13 output or terminal evidence.
	if _, err := pool.Exec(ctx, `UPDATE cip.compute_jobs SET lease_owner=$2 WHERE id=$1 AND status='running'`, successJob.ID, "walk-forward-window-stale-owner"); err != nil {
		t.Fatalf("simulate stale queue lease: %v", err)
	}
	staleRequest := WalkForwardWindowTestSuccessRequest{
		ExperimentID: experimentID, ScheduleFingerprint: schedule.Fingerprint,
		ExecutionID: first.Executions[1].ID, WindowID: first.Executions[1].WindowID,
		SelectionFingerprint: successStart.SelectionFingerprint,
		SelectedTrialID:      successStart.SelectedTrialID, DatasetFingerprint: first.Executions[1].DatasetFingerprint,
		InputFingerprint: successStart.InputFingerprint,
		Attempt:          successStart.Attempt, BacktestRunID: successStart.BacktestRunID,
		JobID: successJob.ID, WorkerID: successWorkerID, FinishedAt: finishedAt,
		Simulation: simulation, Metrics: metrics,
	}
	mismatchedDatasetRequest := staleRequest
	mismatchedDatasetRequest.DatasetFingerprint = strings.Repeat("d", 64)
	if err := finalization.FinalizeSuccess(ctx, mismatchedDatasetRequest); err == nil {
		t.Fatal("successful finalization accepted an M13 result from a different dataset identity")
	}
	if err := finalization.FinalizeSuccess(ctx, staleRequest); err == nil {
		t.Fatal("successful finalization accepted a worker whose lease ownership was revoked")
	}
	var staleResultCount int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM cip.backtest_run_results WHERE run_id=$1`, successStart.BacktestRunID).Scan(&staleResultCount); err != nil {
		t.Fatal(err)
	}
	if staleResultCount != 0 {
		t.Fatalf("stale lease persisted %d M13 result envelopes, want 0", staleResultCount)
	}
	if _, err := pool.Exec(ctx, `UPDATE cip.compute_jobs SET lease_owner=$2 WHERE id=$1 AND status='running'`, successJob.ID, successWorkerID); err != nil {
		t.Fatalf("restore active acceptance lease: %v", err)
	}

	// Inject a failure after M13 result rows have been written but before the
	// evidence manifest can be persisted. Every write must roll back together.
	const failureFunction = "test_fail_walk_forward_window_evidence_insert"
	const failureTrigger = "test_fail_walk_forward_window_evidence_insert"
	if _, err := pool.Exec(ctx, `CREATE OR REPLACE FUNCTION cip.`+failureFunction+`() RETURNS trigger
		LANGUAGE plpgsql AS 'BEGIN RAISE EXCEPTION ''injected walk-forward evidence persistence failure''; END;'`); err != nil {
		t.Fatalf("create evidence failure injection function: %v", err)
	}
	if _, err := pool.Exec(ctx, `CREATE TRIGGER `+failureTrigger+`
		BEFORE INSERT ON cip.experiment_walk_forward_window_test_evidence
		FOR EACH ROW EXECUTE FUNCTION cip.`+failureFunction+`()`); err != nil {
		_, _ = pool.Exec(ctx, `DROP FUNCTION IF EXISTS cip.`+failureFunction+`()`)
		t.Fatalf("create evidence failure injection trigger: %v", err)
	}
	triggerInstalled := true
	defer func() {
		if triggerInstalled {
			_, _ = pool.Exec(context.Background(), `DROP TRIGGER IF EXISTS `+failureTrigger+` ON cip.experiment_walk_forward_window_test_evidence`)
			_, _ = pool.Exec(context.Background(), `DROP FUNCTION IF EXISTS cip.`+failureFunction+`()`)
		}
	}()
	injectedErr := finalization.FinalizeSuccess(ctx, staleRequest)
	if injectedErr == nil || !strings.Contains(injectedErr.Error(), "injected walk-forward evidence persistence failure") {
		t.Fatalf("injected evidence failure = %v, want injected PostgreSQL trigger error", injectedErr)
	}
	if _, err := pool.Exec(ctx, `DROP TRIGGER `+failureTrigger+` ON cip.experiment_walk_forward_window_test_evidence`); err != nil {
		t.Fatalf("remove evidence failure injection trigger: %v", err)
	}
	if _, err := pool.Exec(ctx, `DROP FUNCTION cip.`+failureFunction+`()`); err != nil {
		t.Fatalf("remove evidence failure injection function: %v", err)
	}
	triggerInstalled = false
	var rollbackResultCount, rollbackEvidenceCount int
	var rollbackQueueStatus, rollbackRunStatus, rollbackLifecycleStatus string
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM cip.backtest_run_results WHERE run_id=$1`, successStart.BacktestRunID).Scan(&rollbackResultCount); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM cip.experiment_walk_forward_window_test_evidence WHERE execution_id=$1`, first.Executions[1].ID).Scan(&rollbackEvidenceCount); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT status FROM cip.compute_jobs WHERE id=$1`, successJob.ID).Scan(&rollbackQueueStatus); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT status FROM cip.backtest_run_events WHERE run_id=$1 ORDER BY event_id DESC LIMIT 1`, successStart.BacktestRunID).Scan(&rollbackRunStatus); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT event_type FROM cip.experiment_walk_forward_window_test_execution_events
		WHERE execution_id=$1 ORDER BY event_id DESC LIMIT 1`, first.Executions[1].ID).Scan(&rollbackLifecycleStatus); err != nil {
		t.Fatal(err)
	}
	if rollbackResultCount != 0 || rollbackEvidenceCount != 0 || rollbackQueueStatus != "running" ||
		rollbackRunStatus != string(domainBacktest.BacktestRunRunning) || rollbackLifecycleStatus != "running" {
		t.Fatalf("failed finalization left partial state results/evidence/queue/run/lifecycle=%d/%d/%s/%s/%s",
			rollbackResultCount, rollbackEvidenceCount, rollbackQueueStatus, rollbackRunStatus, rollbackLifecycleStatus)
	}
	if err := finalization.FinalizeSuccess(ctx, staleRequest); err != nil {
		t.Fatalf("atomically finalize successful second window: %v", err)
	}
	completedJob, err := queue.Get(ctx, successJob.ID)
	if err != nil || completedJob.Status != "succeeded" {
		t.Fatalf("successful window queue state = (%+v, %v), want succeeded", completedJob, err)
	}
	runRepository, err := database.NewBacktestRunRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	runManifest, err := runRepository.Get(ctx, successStart.BacktestRunID)
	if err != nil || runManifest.Status != domainBacktest.BacktestRunSucceeded {
		t.Fatalf("successful M13 run manifest = (%+v, %v), want succeeded", runManifest, err)
	}
	resultRepository, err := database.NewBacktestResultRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := resultRepository.Get(ctx, successStart.BacktestRunID); err != nil {
		t.Fatalf("read persisted successful M13 result: %v", err)
	}
	evidenceRepository, err := database.NewExperimentWalkForwardWindowTestEvidenceRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	evidence, err := evidenceRepository.Get(ctx, first.Executions[1].ID)
	if err != nil {
		t.Fatalf("read and verify immutable successful window evidence: %v", err)
	}
	if evidence.BacktestRunID != successStart.BacktestRunID ||
		evidence.InputFingerprint != successStart.InputFingerprint ||
		evidence.SelectionFingerprint != successStart.SelectionFingerprint ||
		evidence.ResultFingerprint == "" || evidence.WindowID != first.Executions[1].WindowID {
		t.Fatalf("successful window evidence does not bind exact M13 execution: %+v", evidence)
	}
	var resultEnvelopeCount, evidenceCount int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM cip.backtest_run_results WHERE run_id=$1`, successStart.BacktestRunID).Scan(&resultEnvelopeCount); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM cip.experiment_walk_forward_window_test_evidence WHERE execution_id=$1`, first.Executions[1].ID).Scan(&evidenceCount); err != nil {
		t.Fatal(err)
	}
	if resultEnvelopeCount != 1 || evidenceCount != 1 {
		t.Fatalf("successful result/evidence counts = %d/%d, want 1/1", resultEnvelopeCount, evidenceCount)
	}
	var successLifecycle string
	if err := pool.QueryRow(ctx, `SELECT event_type FROM cip.experiment_walk_forward_window_test_execution_events
		WHERE execution_id=$1 ORDER BY event_id DESC LIMIT 1`, first.Executions[1].ID).Scan(&successLifecycle); err != nil {
		t.Fatal(err)
	}
	if successLifecycle != "succeeded" {
		t.Fatalf("successful window lifecycle = %q, want succeeded", successLifecycle)
	}

	// The third window proves non-retryable failure reaches a terminal failed
	// state across the queue, M13 run, and immutable window lifecycle.
	failureJob := first.Jobs[2]
	failureWorkerID := "walk-forward-window-permanent-failure-worker"
	if _, err := pool.Exec(ctx, `UPDATE cip.compute_jobs SET priority=32767, available_at=NOW() WHERE id=$1 AND status='queued'`, failureJob.ID); err != nil {
		t.Fatalf("make third window job claimable: %v", err)
	}
	failureClaim, err := queue.Claim(ctx, jobs.ClaimOptions{WorkerID: failureWorkerID, LeaseDuration: time.Minute})
	if err != nil || failureClaim.ID != failureJob.ID {
		t.Fatalf("claim third window job = (%+v, %v), want %s", failureClaim, err, failureJob.ID)
	}
	failureStartedAt := finishedAt.Add(time.Minute)
	failureStart, err := startService.Start(ctx, WalkForwardWindowTestStartRequest{
		ExperimentID: experimentID, ScheduleFingerprint: schedule.Fingerprint,
		ExecutionID: first.Executions[2].ID, JobID: failureJob.ID,
		WorkerID: failureWorkerID, StartedAt: failureStartedAt,
	})
	if err != nil {
		t.Fatalf("start third window before permanent failure: %v", err)
	}
	failureStatus, err := finalization.FinalizeFailure(ctx, WalkForwardWindowTestFailureRequest{
		ExperimentID: experimentID, ScheduleFingerprint: schedule.Fingerprint,
		ExecutionID: first.Executions[2].ID, WindowID: first.Executions[2].WindowID,
		SelectionFingerprint: failureStart.SelectionFingerprint, InputFingerprint: failureStart.InputFingerprint,
		Attempt: failureStart.Attempt, BacktestRunID: failureStart.BacktestRunID,
		JobID: failureJob.ID, WorkerID: failureWorkerID, OccurredAt: failureStartedAt.Add(time.Minute),
		Failure: jobs.JobError{Code: "INVALID_STRATEGY_OUTPUT", Message: "permanent acceptance failure", Retryable: false},
	})
	if err != nil || failureStatus != "failed" {
		t.Fatalf("permanent failure finalization = (%q, %v), want failed", failureStatus, err)
	}
	failedJob, err := queue.Get(ctx, failureJob.ID)
	if err != nil || failedJob.Status != "failed" {
		t.Fatalf("permanent failure queue state = (%+v, %v), want failed", failedJob, err)
	}
	failedRun, err := runRepository.Get(ctx, failureStart.BacktestRunID)
	if err != nil || failedRun.Status != domainBacktest.BacktestRunFailed {
		t.Fatalf("permanent failure M13 run state = (%+v, %v), want failed", failedRun, err)
	}
	var failedLifecycle string
	if err := pool.QueryRow(ctx, `SELECT event_type FROM cip.experiment_walk_forward_window_test_execution_events
		WHERE execution_id=$1 ORDER BY event_id DESC LIMIT 1`, first.Executions[2].ID).Scan(&failedLifecycle); err != nil {
		t.Fatal(err)
	}
	if failedLifecycle != "failed" {
		t.Fatalf("permanent failure lifecycle = %q, want failed", failedLifecycle)
	}
}
