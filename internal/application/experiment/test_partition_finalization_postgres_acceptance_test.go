package experiment

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	domainBacktest "github.com/Fatih918/crypto-tools/internal/backtest"
	domainExperiment "github.com/Fatih918/crypto-tools/internal/experiment"
	"github.com/Fatih918/crypto-tools/internal/jobs"
	"github.com/Fatih918/crypto-tools/internal/platform/database"
	"github.com/jackc/pgx/v5/pgxpool"
)

type testPartitionFinalizationFixture struct {
	experimentID string
	plan         domainExperiment.Plan
	artifact     domainExperiment.SelectionArtifact
	train        domainExperiment.PartitionSelectionEvidence
	validation   domainExperiment.PartitionSelectionEvidence
	execution    domainExperiment.TestPartitionExecution
	queue        *jobs.Repository
	job          jobs.Job
	workerID     string
	start        TestPartitionStart
	now          time.Time
}

func TestTestPartitionFinalizationPostgresAcceptance(t *testing.T) {
	pool := openExperimentSubmissionDatabase(t)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	t.Run("success persists result and completes all ledgers atomically", func(t *testing.T) {
		fixture := newTestPartitionFinalizationFixture(t, ctx, pool, "success", 3)
		service, err := NewTestPartitionFinalizationService(pool)
		if err != nil {
			t.Fatal(err)
		}
		simulation, metrics := finalTestAcceptanceResult(t, fixture)
		finishedAt := fixture.now.Add(4 * time.Minute)
		err = service.FinalizeSuccess(ctx, TestPartitionSuccessFinalizationRequest{
			ExperimentID: fixture.experimentID, ExecutionID: fixture.execution.ID,
			ArtifactFingerprint: fixture.artifact.Fingerprint, SelectedTrialID: fixture.execution.SelectedTrialID,
			InputFingerprint: fixture.execution.InputFingerprint, Attempt: fixture.start.Attempt,
			BacktestRunID: fixture.start.BacktestRunID, JobID: fixture.job.ID,
			WorkerID: fixture.workerID, FinishedAt: finishedAt,
			Simulation: simulation, Metrics: metrics,
		})
		if err != nil {
			t.Fatalf("finalize successful final-test run: %v", err)
		}

		runs, err := database.NewBacktestRunRepository(pool)
		if err != nil {
			t.Fatal(err)
		}
		manifest, err := runs.Get(ctx, fixture.start.BacktestRunID)
		if err != nil {
			t.Fatal(err)
		}
		if manifest.Status != domainBacktest.BacktestRunSucceeded {
			t.Fatalf("M13 run status = %s, want succeeded", manifest.Status)
		}
		results, err := database.NewBacktestResultRepository(pool)
		if err != nil {
			t.Fatal(err)
		}
		persistedSimulation, persistedMetrics, err := results.Get(ctx, fixture.start.BacktestRunID)
		if err != nil {
			t.Fatalf("integrity-read final M13 result: %v", err)
		}
		if persistedSimulation.RunID != fixture.start.BacktestRunID || persistedMetrics.TradeCount != 0 {
			t.Fatalf("persisted final result differs: run=%s metrics=%+v", persistedSimulation.RunID, persistedMetrics)
		}
		var eventType, eventRunID, resultFingerprint string
		if err := pool.QueryRow(ctx, `SELECT event_type, backtest_run_id, result_fingerprint
			FROM cip.experiment_test_partition_execution_events
			WHERE test_partition_execution_id=$1 ORDER BY event_id DESC LIMIT 1`,
			fixture.execution.ID).Scan(&eventType, &eventRunID, &resultFingerprint); err != nil {
			t.Fatal(err)
		}
		if eventType != "succeeded" || eventRunID != fixture.start.BacktestRunID || len(resultFingerprint) != 64 {
			t.Fatalf("final-test terminal event = %s run=%s fingerprint=%q", eventType, eventRunID, resultFingerprint)
		}
		job, err := fixture.queue.Get(ctx, fixture.job.ID)
		if err != nil {
			t.Fatal(err)
		}
		if job.Status != "succeeded" || job.Result["result_fingerprint"] != resultFingerprint {
			t.Fatalf("queue result = %+v, want succeeded with exact result fingerprint", job)
		}
		evidenceRepo, err := database.NewExperimentTestPartitionEvidenceRepository(pool)
		if err != nil {
			t.Fatal(err)
		}
		evidence, err := evidenceRepo.Get(ctx, fixture.execution.ID)
		if err != nil {
			t.Fatalf("integrity-read durable final-test evidence: %v", err)
		}
		if evidence.ExperimentID != fixture.experimentID ||
			evidence.BacktestRunID != fixture.start.BacktestRunID ||
			evidence.ArtifactFingerprint != fixture.artifact.Fingerprint ||
			evidence.InputFingerprint != fixture.execution.InputFingerprint ||
			evidence.ResultFingerprint != resultFingerprint ||
			evidence.SchemaVersion != 1 || len(evidence.SHA256) != 64 {
			t.Fatalf("persisted final-test evidence identity mismatch: %+v", evidence)
		}
		var evidencePayload map[string]any
		if err := json.Unmarshal(evidence.Payload, &evidencePayload); err != nil {
			t.Fatalf("decode durable evidence payload: %v", err)
		}
		if evidencePayload["result_fingerprint"] != resultFingerprint ||
			evidencePayload["test_partition_execution_id"] != fixture.execution.ID {
			t.Fatalf("evidence payload is not bound to final result: %+v", evidencePayload)
		}
	})

	t.Run("retry preserves run then permanent failure terminalizes both ledgers", func(t *testing.T) {
		fixture := newTestPartitionFinalizationFixture(t, ctx, pool, "retry-fail", 3)
		service, err := NewTestPartitionFinalizationService(pool)
		if err != nil {
			t.Fatal(err)
		}
		failure := TestPartitionFailureFinalizationRequest{
			ExperimentID: fixture.experimentID, ExecutionID: fixture.execution.ID,
			ArtifactFingerprint: fixture.artifact.Fingerprint, SelectedTrialID: fixture.execution.SelectedTrialID,
			InputFingerprint: fixture.execution.InputFingerprint, Attempt: fixture.start.Attempt,
			BacktestRunID: fixture.start.BacktestRunID, JobID: fixture.job.ID,
			WorkerID: fixture.workerID, OccurredAt: fixture.now.Add(4 * time.Minute),
			Failure: jobs.JobError{Code: "TRANSIENT", Message: "temporary worker failure", Retryable: true},
		}
		status, err := service.FinalizeFailure(ctx, failure)
		if err != nil || status != "queued" {
			t.Fatalf("retryable finalization = (%q, %v), want queued", status, err)
		}
		if err := assertTestPartitionRetryState(ctx, pool, fixture); err != nil {
			t.Fatalf("retry changed active run/lifecycle: %v", err)
		}

		nextWorker := fixture.workerID + "-retry"
		claimed, err := fixture.queue.Claim(ctx, jobs.ClaimOptions{WorkerID: nextWorker, LeaseDuration: time.Minute})
		if err != nil {
			t.Fatal(err)
		}
		if claimed.ID != fixture.job.ID {
			t.Fatalf("retry claimed job %s, want %s", claimed.ID, fixture.job.ID)
		}
		startService, err := NewTestPartitionStartService(pool)
		if err != nil {
			t.Fatal(err)
		}
		resumed, err := startService.Start(ctx, TestPartitionStartRequest{
			ExperimentID: fixture.experimentID, ArtifactFingerprint: fixture.artifact.Fingerprint,
			TestPartitionExecutionID: fixture.execution.ID, JobID: fixture.job.ID,
			WorkerID: nextWorker, StartedAt: fixture.now.Add(5 * time.Minute),
		})
		if err != nil {
			t.Fatalf("resume final-test run after queue retry: %v", err)
		}
		if !resumed.ReusedExistingRun || resumed.BacktestRunID != fixture.start.BacktestRunID ||
			resumed.Attempt != fixture.start.Attempt {
			t.Fatalf("retry did not retain exact run and attempt: %+v", resumed)
		}

		failure.WorkerID = nextWorker
		failure.OccurredAt = fixture.now.Add(6 * time.Minute)
		failure.Failure = jobs.JobError{Code: "INVALID_DATA", Message: "permanent final-test failure", Retryable: false}
		status, err = service.FinalizeFailure(ctx, failure)
		if err != nil || status != "failed" {
			t.Fatalf("permanent failure finalization = (%q, %v), want failed", status, err)
		}
		if err := assertTestPartitionTerminalState(ctx, pool, fixture, "failed", "failed"); err != nil {
			t.Fatal(err)
		}
		job, err := fixture.queue.Get(ctx, fixture.job.ID)
		if err != nil || job.Status != "failed" {
			t.Fatalf("queue after permanent failure = (%s, %v)", job.Status, err)
		}
	})

	t.Run("success rollback on cancellation request then cancellation finalizes atomically", func(t *testing.T) {
		fixture := newTestPartitionFinalizationFixture(t, ctx, pool, "cancel", 3)
		service, err := NewTestPartitionFinalizationService(pool)
		if err != nil {
			t.Fatal(err)
		}
		if err := fixture.queue.Cancel(ctx, fixture.job.ID); err != nil {
			t.Fatal(err)
		}
		simulation, metrics := finalTestAcceptanceResult(t, fixture)
		err = service.FinalizeSuccess(ctx, TestPartitionSuccessFinalizationRequest{
			ExperimentID: fixture.experimentID, ExecutionID: fixture.execution.ID,
			ArtifactFingerprint: fixture.artifact.Fingerprint, SelectedTrialID: fixture.execution.SelectedTrialID,
			InputFingerprint: fixture.execution.InputFingerprint, Attempt: fixture.start.Attempt,
			BacktestRunID: fixture.start.BacktestRunID, JobID: fixture.job.ID,
			WorkerID: fixture.workerID, FinishedAt: fixture.now.Add(4 * time.Minute),
			Simulation: simulation, Metrics: metrics,
		})
		if !errors.Is(err, jobs.ErrCancellationRequested) {
			t.Fatalf("success finalization error = %v, want cancellation requested", err)
		}
		var resultCount int
		if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM cip.backtest_run_results WHERE run_id=$1`,
			fixture.start.BacktestRunID).Scan(&resultCount); err != nil {
			t.Fatal(err)
		}
		if resultCount != 0 {
			t.Fatalf("rolled-back success left %d result envelopes", resultCount)
		}
		var evidenceCount int
		if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM cip.experiment_test_partition_evidence_artifacts
			WHERE test_partition_execution_id=$1`, fixture.execution.ID).Scan(&evidenceCount); err != nil {
			t.Fatal(err)
		}
		if evidenceCount != 0 {
			t.Fatalf("rolled-back success left %d final-test evidence artifacts", evidenceCount)
		}
		if err := assertTestPartitionRunningState(ctx, pool, fixture); err != nil {
			t.Fatalf("failed success transaction changed ledgers: %v", err)
		}

		status, err := service.FinalizeFailure(ctx, TestPartitionFailureFinalizationRequest{
			ExperimentID: fixture.experimentID, ExecutionID: fixture.execution.ID,
			ArtifactFingerprint: fixture.artifact.Fingerprint, SelectedTrialID: fixture.execution.SelectedTrialID,
			InputFingerprint: fixture.execution.InputFingerprint, Attempt: fixture.start.Attempt,
			BacktestRunID: fixture.start.BacktestRunID, JobID: fixture.job.ID,
			WorkerID: fixture.workerID, OccurredAt: fixture.now.Add(5 * time.Minute),
			Failure: jobs.JobError{Code: "CANCELLED", Message: "cancellation acknowledged", Retryable: true},
		})
		if err != nil || status != "cancelled" {
			t.Fatalf("cancellation finalization = (%q, %v), want cancelled", status, err)
		}
		if err := assertTestPartitionTerminalState(ctx, pool, fixture, "cancelled", "cancelled"); err != nil {
			t.Fatal(err)
		}
		job, err := fixture.queue.Get(ctx, fixture.job.ID)
		if err != nil || job.Status != "cancelled" {
			t.Fatalf("queue after cancellation = (%s, %v)", job.Status, err)
		}
	})
}

func newTestPartitionFinalizationFixture(
	t *testing.T, ctx context.Context, pgxPool *pgxpool.Pool, suffix string, maxAttempts int,
) testPartitionFinalizationFixture {
	t.Helper()
	experimentID := submissionUUID(t)
	input := trialStartTestInput()
	input.Dataset.ID = "test-finalization-" + suffix + "-" + experimentID
	input.Dataset.Fingerprint = domainBacktest.FingerprintDataset([]byte(experimentID + suffix))
	plan, err := domainExperiment.BuildPlan(trialStartTestDefinition(), input, []domainExperiment.ParameterGridDimension{
		{Name: "window", Values: []json.RawMessage{json.RawMessage("3")}},
		{Name: "threshold", Values: []json.RawMessage{json.RawMessage("1.0")}},
	}, 100, domainExperiment.DefaultResourceLimits())
	if err != nil {
		t.Fatalf("build immutable plan: %v", err)
	}
	now := time.Now().UTC().Truncate(time.Microsecond)
	sourceSplit, err := domainExperiment.BuildChronologicalSplit(
		plan.DatasetFingerprint, plan.BaseInput.Range, plan.BaseInput.Scopes, domainExperiment.DefaultSplitRatios(),
	)
	if err != nil {
		t.Fatal(err)
	}
	split, err := domainExperiment.ApplyPurgeEmbargo(sourceSplit, domainExperiment.PurgeEmbargoPolicy{
		PurgeDuration: time.Hour, EmbargoDuration: time.Hour,
	})
	if err != nil {
		t.Fatal(err)
	}
	plans, err := database.NewExperimentRepository(pgxPool)
	if err != nil {
		t.Fatal(err)
	}
	if err := plans.Create(ctx, experimentID, plan, now); err != nil {
		t.Fatalf("persist immutable plan: %v", err)
	}
	trial := plan.Trials[0]
	executionFingerprint := testStartExecutionAssumptionsFingerprint(t, plan.BaseInput)
	train := createTestStartSelectionEvidence(t, ctx, pgxPool, experimentID, plan, split, trial, domainExperiment.PartitionTrain, executionFingerprint, "c")
	validation := createTestStartSelectionEvidence(t, ctx, pgxPool, experimentID, plan, split, trial, domainExperiment.PartitionValidation, executionFingerprint, "d")
	artifact, err := domainExperiment.BuildSelectionArtifact(plan, split, domainExperiment.SelectionPolicy{
		ID: "finalization-acceptance-" + suffix, Version: 1,
		PrimaryMetric:   domainExperiment.SelectionMetricTotalReturnPercent,
		Direction:       domainExperiment.SelectionMaximize,
		MinTrainSamples: 1, MinValidationSamples: 1,
	}, []domainExperiment.TrialSelectionEvidence{{
		TrialID: trial.ID, Ordinal: trial.Ordinal, ParameterFingerprint: trial.ParameterFingerprint,
		Status: domainExperiment.TrialSucceeded, Train: &train, Validation: &validation,
	}})
	if err != nil {
		t.Fatalf("build frozen selection artifact: %v", err)
	}
	selections, err := database.NewExperimentSelectionRepository(pgxPool)
	if err != nil {
		t.Fatal(err)
	}
	if created, err := selections.Store(ctx, experimentID, artifact, now.Add(time.Minute)); err != nil || !created {
		t.Fatalf("persist frozen selection: created=%v err=%v", created, err)
	}
	if _, err := selections.Get(ctx, experimentID, artifact.Fingerprint); err != nil {
		t.Fatalf("integrity-read frozen selection: %v", err)
	}
	executionService, err := NewTestPartitionExecutionService(pgxPool)
	if err != nil {
		t.Fatal(err)
	}
	execution, created, err := executionService.Create(ctx, TestPartitionExecutionRequest{
		ExperimentID: experimentID, ArtifactFingerprint: artifact.Fingerprint,
		CreatedAt: now.Add(2 * time.Minute),
	})
	if err != nil || !created {
		t.Fatalf("persist test execution identity: created=%v err=%v", created, err)
	}
	queue, err := jobs.NewRepositoryWithConfig(pgxPool, jobs.RepositoryConfig{MaxPendingJobs: 10000})
	if err != nil {
		t.Fatal(err)
	}
	cancelUnrelatedQueuedJobs(t, ctx, pgxPool, queue, experimentID)
	workerID := "test-finalization-" + suffix + "-" + experimentID
	job, err := queue.Enqueue(ctx, jobs.EnqueueRequest{
		JobType: TestPartitionExecuteJobType, SchemaVersion: TestPartitionExecuteJobSchema,
		Payload:       map[string]any{"experiment_id": experimentID, "test_partition_execution_id": execution.ID},
		CorrelationID: experimentID, IdempotencyKey: "test-finalization:" + suffix + ":" + execution.ID,
		Priority: 32767, MaxAttempts: maxAttempts, AvailableAt: now.Add(-time.Minute),
	})
	if err != nil {
		t.Fatal(err)
	}
	claimed, err := queue.Claim(ctx, jobs.ClaimOptions{WorkerID: workerID, LeaseDuration: time.Minute})
	if err != nil || claimed.ID != job.ID {
		t.Fatalf("claim final-test queue job: claimed=%s err=%v", claimed.ID, err)
	}
	startService, err := NewTestPartitionStartService(pgxPool)
	if err != nil {
		t.Fatal(err)
	}
	start, err := startService.Start(ctx, TestPartitionStartRequest{
		ExperimentID: experimentID, ArtifactFingerprint: artifact.Fingerprint,
		TestPartitionExecutionID: execution.ID, JobID: job.ID,
		WorkerID: workerID, StartedAt: now.Add(3 * time.Minute),
	})
	if err != nil {
		t.Fatalf("start final-test M13 run: %v", err)
	}
	return testPartitionFinalizationFixture{
		experimentID: experimentID, plan: plan, artifact: artifact,
		train: train, validation: validation, execution: execution,
		queue: queue, job: job, workerID: workerID, start: start, now: now,
	}
}

func finalTestAcceptanceResult(t *testing.T, fixture testPartitionFinalizationFixture) (domainBacktest.PortfolioSimulationResult, domainBacktest.PerformanceMetrics) {
	t.Helper()
	input := fixture.plan.BaseInput
	simulation := domainBacktest.PortfolioSimulationResult{
		RunID: fixture.start.BacktestRunID, DatasetFingerprint: fixture.plan.DatasetFingerprint,
		TradingCosts: input.TradingCosts, CarryCosts: input.CarryCosts,
		Equity: []domainBacktest.PortfolioEquityPoint{{
			At:   fixture.execution.Range.Start.Add(time.Hour),
			Cash: "10000", Equity: "10000", OpenPositions: 0,
		}},
		CarryRecords: []domainBacktest.PortfolioCarryRecord{},
		Trades:       []domainBacktest.TradeRecord{},
		Rejections:   []domainBacktest.PortfolioOrderRejection{},
	}
	metrics := domainBacktest.PerformanceMetrics{
		Policy: input.Performance, TradeMetricsStatus: domainBacktest.MetricUnavailable,
		TradeCount: 0, ProfitFactorStatus: domainBacktest.MetricUnavailable,
		TotalReturnPercent: "0", PeriodReturns: []domainBacktest.PeriodReturn{},
		MaxDrawdownAbsolute: "0", MaxDrawdownPercent: "0", ExposurePercent: "0",
		BenchmarkStatus: domainBacktest.MetricUnavailable,
	}
	if err := simulation.Validate(); err != nil {
		t.Fatalf("validate synthetic final-test result: %v", err)
	}
	return simulation, metrics
}

func assertTestPartitionRetryState(ctx context.Context, pool *pgxpool.Pool, fixture testPartitionFinalizationFixture) error {
	var runStatus, eventType, eventRunID, queueStatus string
	if err := pool.QueryRow(ctx, `SELECT status FROM cip.backtest_run_events
		WHERE run_id=$1 ORDER BY event_id DESC LIMIT 1`, fixture.start.BacktestRunID).Scan(&runStatus); err != nil {
		return err
	}
	if err := pool.QueryRow(ctx, `SELECT event_type, backtest_run_id FROM cip.experiment_test_partition_execution_events
		WHERE test_partition_execution_id=$1 ORDER BY event_id DESC LIMIT 1`, fixture.execution.ID).Scan(&eventType, &eventRunID); err != nil {
		return err
	}
	if err := pool.QueryRow(ctx, `SELECT status FROM cip.compute_jobs WHERE id=$1`, fixture.job.ID).Scan(&queueStatus); err != nil {
		return err
	}
	if runStatus != "running" || eventType != "running" || eventRunID != fixture.start.BacktestRunID || queueStatus != "queued" {
		return fmt.Errorf("run=%s test-event=%s/%s queue=%s; want running/running/%s/queued",
			runStatus, eventType, eventRunID, queueStatus, fixture.start.BacktestRunID)
	}
	return nil
}

func assertTestPartitionRunningState(ctx context.Context, pool *pgxpool.Pool, fixture testPartitionFinalizationFixture) error {
	var runStatus, eventType, eventRunID, queueStatus string
	if err := pool.QueryRow(ctx, `SELECT status FROM cip.backtest_run_events
		WHERE run_id=$1 ORDER BY event_id DESC LIMIT 1`, fixture.start.BacktestRunID).Scan(&runStatus); err != nil {
		return err
	}
	if err := pool.QueryRow(ctx, `SELECT event_type, backtest_run_id FROM cip.experiment_test_partition_execution_events
		WHERE test_partition_execution_id=$1 ORDER BY event_id DESC LIMIT 1`, fixture.execution.ID).Scan(&eventType, &eventRunID); err != nil {
		return err
	}
	if err := pool.QueryRow(ctx, `SELECT status FROM cip.compute_jobs WHERE id=$1`, fixture.job.ID).Scan(&queueStatus); err != nil {
		return err
	}
	if runStatus != "running" || eventType != "running" || eventRunID != fixture.start.BacktestRunID || queueStatus != "running" {
		return fmt.Errorf("run=%s test-event=%s/%s queue=%s", runStatus, eventType, eventRunID, queueStatus)
	}
	return nil
}

func assertTestPartitionTerminalState(ctx context.Context, pool *pgxpool.Pool, fixture testPartitionFinalizationFixture, expectedRun, expectedEvent string) error {
	var runStatus, eventType, eventRunID string
	if err := pool.QueryRow(ctx, `SELECT status FROM cip.backtest_run_events
		WHERE run_id=$1 ORDER BY event_id DESC LIMIT 1`, fixture.start.BacktestRunID).Scan(&runStatus); err != nil {
		return err
	}
	if err := pool.QueryRow(ctx, `SELECT event_type, backtest_run_id FROM cip.experiment_test_partition_execution_events
		WHERE test_partition_execution_id=$1 ORDER BY event_id DESC LIMIT 1`, fixture.execution.ID).Scan(&eventType, &eventRunID); err != nil {
		return err
	}
	if runStatus != expectedRun || eventType != expectedEvent || eventRunID != fixture.start.BacktestRunID {
		return fmt.Errorf("run=%s test-event=%s/%s, want %s/%s/%s", runStatus, eventType, eventRunID, expectedRun, expectedEvent, fixture.start.BacktestRunID)
	}
	return nil
}
