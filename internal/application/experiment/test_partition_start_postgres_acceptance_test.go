package experiment

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	domainBacktest "github.com/Fatih918/crypto-tools/internal/backtest"
	domainExperiment "github.com/Fatih918/crypto-tools/internal/experiment"
	"github.com/Fatih918/crypto-tools/internal/jobs"
	"github.com/Fatih918/crypto-tools/internal/platform/database"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestTestPartitionStartPostgresAcceptance(t *testing.T) {
	pool := openExperimentSubmissionDatabase(t)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	experimentID := submissionUUID(t)
	input := trialStartTestInput()
	input.Dataset.ID = "test-start-acceptance-" + experimentID
	input.Dataset.Fingerprint = domainBacktest.FingerprintDataset([]byte(experimentID))
	plan, err := domainExperiment.BuildPlan(trialStartTestDefinition(), input, []domainExperiment.ParameterGridDimension{
		{Name: "window", Values: []json.RawMessage{json.RawMessage("3")}},
		{Name: "threshold", Values: []json.RawMessage{json.RawMessage("1.0")}},
	}, 100, domainExperiment.DefaultResourceLimits())
	if err != nil {
		t.Fatalf("build immutable experiment plan: %v", err)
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
	train := createTestStartSelectionEvidence(t, ctx, pool, experimentID, plan, split, trial, domainExperiment.PartitionTrain, executionFingerprint, "a")
	validation := createTestStartSelectionEvidence(t, ctx, pool, experimentID, plan, split, trial, domainExperiment.PartitionValidation, executionFingerprint, "b")
	policy := domainExperiment.SelectionPolicy{
		ID: "test-start-acceptance", Version: 1,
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
	readBack, err := selections.Get(ctx, experimentID, artifact.Fingerprint)
	if err != nil {
		t.Fatalf("integrity-read frozen selection artifact: %v", err)
	}
	if readBack.Fingerprint != artifact.Fingerprint || readBack.Selection.SelectedTrialID != trial.ID {
		t.Fatalf("frozen selection read-back differs: %+v", readBack.Selection)
	}

	executionService, err := NewTestPartitionExecutionService(pool)
	if err != nil {
		t.Fatalf("create test execution service: %v", err)
	}
	execution, created, err := executionService.Create(ctx, TestPartitionExecutionRequest{
		ExperimentID: experimentID, ArtifactFingerprint: readBack.Fingerprint,
		CreatedAt: now.Add(2 * time.Minute),
	})
	if err != nil || !created {
		t.Fatalf("persist test execution identity = (created=%v, err=%v)", created, err)
	}
	persistedExecution, err := executionService.Get(ctx, experimentID, execution.ID)
	if err != nil {
		t.Fatalf("integrity-read persisted test execution: %v", err)
	}
	if persistedExecution.ID != execution.ID ||
		persistedExecution.SelectionArtifactFingerprint != readBack.Fingerprint ||
		persistedExecution.SelectedTrialID != readBack.Selection.SelectedTrialID {
		t.Fatalf("persisted test execution does not match frozen selection: %+v", persistedExecution)
	}

	queue, err := jobs.NewRepositoryWithConfig(pool, jobs.RepositoryConfig{MaxPendingJobs: 10000})
	if err != nil {
		t.Fatalf("create PostgreSQL queue repository: %v", err)
	}
	cancelUnrelatedQueuedJobs(t, ctx, pool, queue, experimentID)
	workerID := "test-partition-start-acceptance-worker"
	job, err := queue.Enqueue(ctx, jobs.EnqueueRequest{
		JobType: TestPartitionExecuteJobType, SchemaVersion: TestPartitionExecuteJobSchema,
		Payload: map[string]any{
			"experiment_id": experimentID, "test_partition_execution_id": execution.ID,
		},
		CorrelationID: experimentID, IdempotencyKey: "test-start-acceptance:" + experimentID + ":" + execution.ID,
		Priority: 32767, MaxAttempts: 2, AvailableAt: now.Add(-time.Minute),
	})
	if err != nil {
		t.Fatalf("enqueue final-test job: %v", err)
	}
	claimed, err := queue.Claim(ctx, jobs.ClaimOptions{WorkerID: workerID, LeaseDuration: time.Minute})
	if err != nil {
		t.Fatalf("claim final-test job: %v", err)
	}
	if claimed.ID != job.ID {
		t.Fatalf("claimed job %s, want final-test job %s", claimed.ID, job.ID)
	}

	service, err := NewTestPartitionStartService(pool)
	if err != nil {
		t.Fatalf("create PostgreSQL test-start service: %v", err)
	}
	request := TestPartitionStartRequest{
		ExperimentID: experimentID, ArtifactFingerprint: artifact.Fingerprint,
		TestPartitionExecutionID: execution.ID, JobID: job.ID,
		WorkerID: workerID, StartedAt: now.Add(3 * time.Minute),
	}

	// A lease-owner mismatch must roll back without creating an M13 run or
	// advancing the append-only test lifecycle ledger.
	wrongLeaseRequest := request
	wrongLeaseRequest.WorkerID = workerID + "-wrong"
	if _, err := service.Start(ctx, wrongLeaseRequest); err == nil {
		t.Fatal("start accepted a queue lease owned by another worker")
	}
	var eventsAfterRejectedStart int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM cip.experiment_test_partition_execution_events
		WHERE test_partition_execution_id=$1`, execution.ID).Scan(&eventsAfterRejectedStart); err != nil {
		t.Fatalf("count lifecycle after rejected start: %v", err)
	}
	if eventsAfterRejectedStart != 1 {
		t.Fatalf("lifecycle events after rejected lease = %d, want initial queued event only", eventsAfterRejectedStart)
	}

	first, err := service.Start(ctx, request)
	if err != nil {
		t.Fatalf("start final-test M13 run: %v", err)
	}
	if first.Attempt != 1 || first.BacktestRunID == "" || first.ReusedExistingRun {
		t.Fatalf("unexpected first final-test start: %+v", first)
	}
	if first.ArtifactFingerprint != artifact.Fingerprint ||
		first.InputFingerprint != execution.InputFingerprint || first.SelectedTrialID != trial.ID {
		t.Fatalf("start result lost frozen selection or execution identity: %+v", first)
	}

	runRepository, err := database.NewBacktestRunRepository(pool)
	if err != nil {
		t.Fatalf("create M13 run repository: %v", err)
	}
	manifest, err := runRepository.Get(ctx, first.BacktestRunID)
	if err != nil {
		t.Fatalf("read started M13 run: %v", err)
	}
	if manifest.Status != domainBacktest.BacktestRunRunning ||
		manifest.InputFingerprint != execution.InputFingerprint ||
		manifest.Input.Range != execution.Range ||
		manifest.Input.Dataset.Fingerprint != plan.DatasetFingerprint {
		t.Fatalf("M13 run does not match frozen test identity: %+v", manifest)
	}

	// Re-delivery while the same queue lease is active must resume the exact
	// running M13 run, not create a second manifest or lifecycle event.
	request.StartedAt = request.StartedAt.Add(time.Second)
	retry, err := service.Start(ctx, request)
	if err != nil {
		t.Fatalf("resume running final-test start: %v", err)
	}
	if retry.BacktestRunID != first.BacktestRunID || retry.Attempt != first.Attempt ||
		!retry.ReusedExistingRun || retry.InputFingerprint != first.InputFingerprint {
		t.Fatalf("running final-test retry did not reuse the exact run: first=%+v retry=%+v", first, retry)
	}

	var totalEvents, runningEvents, boundRunningEvents int
	if err := pool.QueryRow(ctx, `SELECT
		COUNT(*),
		COUNT(*) FILTER (WHERE event_type='running'),
		COUNT(*) FILTER (WHERE event_type='running' AND backtest_run_id=$2)
		FROM cip.experiment_test_partition_execution_events
		WHERE test_partition_execution_id=$1`, execution.ID, first.BacktestRunID).Scan(
		&totalEvents, &runningEvents, &boundRunningEvents,
	); err != nil {
		t.Fatalf("inspect final-test lifecycle events: %v", err)
	}
	if totalEvents != 2 || runningEvents != 1 || boundRunningEvents != 1 {
		t.Fatalf("final-test lifecycle total=%d running=%d bound=%d; want 2, 1, 1",
			totalEvents, runningEvents, boundRunningEvents)
	}
}

func cancelUnrelatedQueuedJobs(t *testing.T, ctx context.Context, pool *pgxpool.Pool, queue *jobs.Repository, experimentID string) {
	t.Helper()
	rows, err := pool.Query(ctx, `SELECT id::text FROM cip.compute_jobs
		WHERE status='queued' AND correlation_id <> $1::uuid
		ORDER BY priority DESC, available_at, created_at`, experimentID)
	if err != nil {
		t.Fatalf("list unrelated queued final-test jobs: %v", err)
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			t.Fatalf("scan unrelated final-test job: %v", err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		t.Fatalf("iterate unrelated final-test jobs: %v", err)
	}
	rows.Close()
	for _, id := range ids {
		if err := queue.Cancel(ctx, id); err != nil {
			t.Fatalf("cancel unrelated final-test job %s: %v", id, err)
		}
	}
}

func createTestStartSelectionEvidence(
	t *testing.T,
	ctx context.Context,
	pool *pgxpool.Pool,
	experimentID string,
	plan domainExperiment.Plan,
	split domainExperiment.LeakageSafeSplit,
	trial domainExperiment.Trial,
	partitionName domainExperiment.PartitionName,
	executionFingerprint string,
	digestChar string,
) domainExperiment.PartitionSelectionEvidence {
	t.Helper()
	var partition domainExperiment.LeakageSafePartition
	for _, candidate := range split.Partitions {
		if candidate.Name == partitionName {
			partition = candidate
			break
		}
	}
	if partition.Name == "" {
		t.Fatalf("partition %q missing from leakage-safe split", partitionName)
	}
	input, err := plan.InputForTrial(trial.Ordinal)
	if err != nil {
		t.Fatal(err)
	}
	input.Range = partition.UsableRange
	inputFingerprint, err := domainBacktest.FingerprintBacktestInput(input)
	if err != nil {
		t.Fatal(err)
	}

	runID := fmt.Sprintf("test-start-%s-%s-%s", experimentID, trial.ID, partitionName)
	resultFingerprint := strings.Repeat(digestChar, 64)
	createdAt := time.Now().UTC().Truncate(time.Microsecond)
	startedAt, finishedAt := createdAt.Add(time.Second), createdAt.Add(2*time.Second)
	manifest := domainBacktest.BacktestRunManifest{
		SchemaVersion: domainBacktest.BacktestRunManifestSchemaVersion,
		RunID:         runID, Input: input, InputFingerprint: inputFingerprint,
		Status: domainBacktest.BacktestRunSucceeded, CreatedAt: createdAt,
		StartedAt: &startedAt, FinishedAt: &finishedAt,
		Warnings: []string{}, MissingData: []domainBacktest.BacktestMissingData{},
	}
	manifestPayload, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	tradingCosts, err := json.Marshal(input.TradingCosts)
	if err != nil {
		t.Fatal(err)
	}
	carryCosts, err := json.Marshal(input.CarryCosts)
	if err != nil {
		t.Fatal(err)
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	if _, err := tx.Exec(ctx, `INSERT INTO cip.backtest_runs
		(run_id, manifest_schema_version, input_fingerprint, manifest, created_at)
		VALUES ($1,$2,$3,$4::jsonb,$5)`,
		runID, manifest.SchemaVersion, inputFingerprint, string(manifestPayload), createdAt); err != nil {
		t.Fatalf("insert successful M13 evidence manifest: %v", err)
	}
	for _, status := range []domainBacktest.BacktestRunStatus{
		domainBacktest.BacktestRunQueued, domainBacktest.BacktestRunRunning, domainBacktest.BacktestRunSucceeded,
	} {
		occurredAt := createdAt
		if status == domainBacktest.BacktestRunRunning {
			occurredAt = startedAt
		}
		if status == domainBacktest.BacktestRunSucceeded {
			occurredAt = finishedAt
		}
		if _, err := tx.Exec(ctx, `INSERT INTO cip.backtest_run_events (run_id,status,occurred_at)
			VALUES ($1,$2,$3)`, runID, string(status), occurredAt); err != nil {
			t.Fatalf("insert M13 lifecycle %s: %v", status, err)
		}
	}
	if _, err := tx.Exec(ctx, `INSERT INTO cip.backtest_run_results
		(run_id,result_schema_version,result_fingerprint,trading_cost_policy,carry_cost_policy)
		VALUES ($1,1,$2,$3::jsonb,$4::jsonb)`,
		runID, resultFingerprint, string(tradingCosts), string(carryCosts)); err != nil {
		t.Fatalf("insert M13 result identity: %v", err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatalf("commit M13 evidence fixture: %v", err)
	}

	sampleStart := partition.UsableRange.Start.Add(2 * time.Hour)
	samples := []domainExperiment.SampleWindow{{
		SampleID:     trial.ID + "-" + string(partitionName) + "-sample",
		Partition:    partitionName,
		FeatureRange: domainExperiment.UTCInterval{Start: sampleStart, End: sampleStart.Add(time.Hour)},
		AvailableAt:  sampleStart.Add(time.Hour),
		OutcomeRange: domainExperiment.UTCInterval{Start: sampleStart.Add(time.Hour), End: sampleStart.Add(2 * time.Hour)},
	}}
	sampleValidation, err := domainExperiment.ValidateSampleWindows(split, samples)
	if err != nil {
		t.Fatalf("validate %s sample provenance: %v", partitionName, err)
	}
	return domainExperiment.PartitionSelectionEvidence{
		Partition: partitionName, RunID: runID, ResultFingerprint: resultFingerprint,
		InputFingerprint: inputFingerprint, Range: partition.UsableRange,
		DatasetFingerprint: plan.DatasetFingerprint, Strategy: plan.Strategy,
		ImplementationID: plan.ImplementationID, ParameterFingerprint: trial.ParameterFingerprint,
		ExecutionAssumptionsFingerprint: executionFingerprint,
		EngineVersion:                   plan.BaseInput.EngineVersion, PerformancePolicy: plan.BaseInput.Performance,
		SampleValidation: sampleValidation,
		Metrics: domainBacktest.PerformanceMetrics{
			Policy: plan.BaseInput.Performance, TradeMetricsStatus: domainBacktest.MetricAvailable,
			TradeCount: 1, NetExpectancyPerTrade: "1", AverageRealizedR: "1",
			ProfitFactorStatus: domainBacktest.MetricAvailable, ProfitFactor: "1",
			TotalReturnPercent: "1", MaxDrawdownPercent: "0", ExposurePercent: "1",
		},
	}
}

func testStartExecutionAssumptionsFingerprint(t *testing.T, input domainBacktest.BacktestReproducibilityInput) string {
	t.Helper()
	payload := struct {
		UniversePolicy string                           `json:"universe_policy"`
		Execution      domainBacktest.ExecutionPolicy   `json:"execution"`
		Portfolio      domainBacktest.PortfolioConfig   `json:"portfolio"`
		TradingCosts   domainBacktest.TradingCostPolicy `json:"trading_costs"`
		CarryCosts     domainBacktest.CarryCostPolicy   `json:"carry_costs"`
		EngineVersion  string                           `json:"engine_version"`
		Performance    domainBacktest.PerformancePolicy `json:"performance"`
	}{
		input.UniversePolicy, input.Execution, input.Portfolio, input.TradingCosts,
		input.CarryCosts, input.EngineVersion, input.Performance,
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:])
}
