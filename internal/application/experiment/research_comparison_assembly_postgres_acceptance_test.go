package experiment

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"
	"time"

	domainBacktest "github.com/Fatih918/crypto-tools/internal/backtest"
	domainExperiment "github.com/Fatih918/crypto-tools/internal/experiment"
	"github.com/Fatih918/crypto-tools/internal/jobs"
	"github.com/Fatih918/crypto-tools/internal/platform/database"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestResearchComparisonAssemblerPostgresAcceptance(t *testing.T) {
	pool := openExperimentSubmissionDatabase(t)
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	first := newTestPartitionFinalizationFixture(t, ctx, pool, "comparison-first", 3)
	finalizer, err := NewTestPartitionFinalizationService(pool)
	if err != nil {
		t.Fatal(err)
	}
	firstSimulation, firstMetrics := finalTestAcceptanceResult(t, first)
	if err := finalizer.FinalizeSuccess(ctx, TestPartitionSuccessFinalizationRequest{
		ExperimentID: first.experimentID, ExecutionID: first.execution.ID,
		ArtifactFingerprint: first.artifact.Fingerprint, SelectedTrialID: first.execution.SelectedTrialID,
		InputFingerprint: first.execution.InputFingerprint, Attempt: first.start.Attempt,
		BacktestRunID: first.start.BacktestRunID, JobID: first.job.ID, WorkerID: first.workerID,
		FinishedAt: first.now.Add(4 * time.Minute), Simulation: firstSimulation, Metrics: firstMetrics,
	}); err != nil {
		t.Fatalf("finalize first comparison source: %v", err)
	}

	second := newAdditionalTestPartitionFinalizationFixture(t, ctx, pool, first, "comparison-second")
	secondSimulation, secondMetrics := finalTestAcceptanceResult(t, second)
	if err := finalizer.FinalizeSuccess(ctx, TestPartitionSuccessFinalizationRequest{
		ExperimentID: second.experimentID, ExecutionID: second.execution.ID,
		ArtifactFingerprint: second.artifact.Fingerprint, SelectedTrialID: second.execution.SelectedTrialID,
		InputFingerprint: second.execution.InputFingerprint, Attempt: second.start.Attempt,
		BacktestRunID: second.start.BacktestRunID, JobID: second.job.ID, WorkerID: second.workerID,
		FinishedAt: second.now.Add(7 * time.Minute), Simulation: secondSimulation, Metrics: secondMetrics,
	}); err != nil {
		t.Fatalf("finalize second comparison source: %v", err)
	}

	runRepository, err := database.NewBacktestRunRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	resultRepository, err := database.NewBacktestResultRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	evidenceRepository, err := database.NewExperimentTestPartitionEvidenceRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	walkForwardEvidenceRepository, err := database.NewExperimentWalkForwardWindowTestEvidenceRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	reportRepository, err := database.NewExperimentResearchComparisonReportRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	assembler, err := NewResearchComparisonAssembler(
		runRepository, resultRepository, evidenceRepository,
		walkForwardEvidenceRepository, reportRepository,
	)
	if err != nil {
		t.Fatal(err)
	}
	assembler.now = func() time.Time { return first.now.Add(8 * time.Minute) }

	request := AssembleResearchComparisonRequest{
		ExperimentID: first.experimentID,
		Sources: []ComparisonEvidenceReference{
			{Kind: ComparisonFinalTestEvidence, ID: first.execution.ID},
			{Kind: ComparisonFinalTestEvidence, ID: second.execution.ID},
		},
	}
	assembled, err := assembler.Assemble(ctx, request)
	if err != nil {
		t.Fatalf("assemble verified PostgreSQL comparison sources: %v", err)
	}
	if !assembled.Created || assembled.Artifact.Report.SourceCount != 2 {
		t.Fatalf("unexpected first assembly: created=%v source_count=%d", assembled.Created, assembled.Artifact.Report.SourceCount)
	}
	persisted, err := reportRepository.Get(ctx, first.experimentID, assembled.Artifact.Cohort.Fingerprint)
	if err != nil {
		t.Fatalf("integrity-read assembled comparison report: %v", err)
	}
	if persisted.Fingerprint != assembled.Artifact.Fingerprint || len(persisted.Sources) != 2 {
		t.Fatalf("persisted report differs from assembled artifact: %+v", persisted)
	}

	replayed, err := assembler.Assemble(ctx, request)
	if err != nil {
		t.Fatalf("replay identical comparison assembly: %v", err)
	}
	if replayed.Created {
		t.Fatal("identical comparison assembly must be idempotent")
	}


	if _, err := assembler.Assemble(ctx, AssembleResearchComparisonRequest{
		ExperimentID: first.experimentID,
		Sources: []ComparisonEvidenceReference{
			{Kind: ComparisonFinalTestEvidence, ID: "missing-final-test-evidence"},
			{Kind: ComparisonFinalTestEvidence, ID: second.execution.ID},
		},
	}); err == nil {
		t.Fatal("missing evidence must fail closed")
	}

	firstEvidence, err := evidenceRepository.Get(ctx, first.execution.ID)
	if err != nil {
		t.Fatal(err)
	}
	secondEvidence, err := evidenceRepository.Get(ctx, second.execution.ID)
	if err != nil {
		t.Fatal(err)
	}

	mismatchedResult := rewriteComparisonEvidenceForAcceptance(t, ctx, pool, secondEvidence, "result_fingerprint", strings.Repeat("f", 64), true)
	if _, err := assembler.Assemble(ctx, request); err == nil || !strings.Contains(err.Error(), "result fingerprint") {
		t.Fatalf("result fingerprint mismatch error = %v, want fail-closed mismatch", err)
	}
	restoreComparisonEvidenceForAcceptance(t, ctx, pool, secondEvidence)

	mismatchedInput := rewriteComparisonEvidenceForAcceptance(t, ctx, pool, secondEvidence, "input_fingerprint", strings.Repeat("e", 64), true)
	if _, err := assembler.Assemble(ctx, request); err == nil || !strings.Contains(err.Error(), "input fingerprint") {
		t.Fatalf("input fingerprint mismatch error = %v, want fail-closed mismatch", err)
	}
	restoreComparisonEvidenceForAcceptance(t, ctx, pool, secondEvidence)

	manifest, err := runRepository.Get(ctx, second.start.BacktestRunID)
	if err != nil {
		t.Fatal(err)
	}
	manifest.Input.Strategy.ImplementationID = "comparison-incompatible-implementation"
	manifest.InputFingerprint, err = domainBacktest.FingerprintBacktestInput(manifest.Input)
	if err != nil {
		t.Fatal(err)
	}
	persistComparisonManifestMutationForAcceptance(t, ctx, pool, manifest)
	rewriteComparisonEvidenceForAcceptance(t, ctx, pool, secondEvidence, "input_fingerprint", manifest.InputFingerprint, true)
	if _, err := assembler.Assemble(ctx, request); err == nil || !strings.Contains(err.Error(), "incompatible with the comparison cohort") {
		t.Fatalf("incompatible identity error = %v, want fail-closed incompatibility", err)
	}

	rewriteComparisonEvidenceForAcceptance(t, ctx, pool, firstEvidence, "tamper_marker", "corrupted", false)
	if _, err := assembler.Assemble(ctx, request); err == nil || !strings.Contains(err.Error(), "digest verification failed") {
		t.Fatalf("corrupted evidence error = %v, want digest verification failure", err)
	}
	_ = mismatchedResult
	_ = mismatchedInput
}

func newAdditionalTestPartitionFinalizationFixture(
	t *testing.T,
	ctx context.Context,
	pool *pgxpool.Pool,
	base testPartitionFinalizationFixture,
	suffix string,
) testPartitionFinalizationFixture {
	t.Helper()
	trial := base.plan.Trials[0]
	train := base.train
	validation := base.validation
	artifact, err := domainExperiment.BuildSelectionArtifact(base.plan, base.artifact.LeakageSafeSplit, domainExperiment.SelectionPolicy{
		ID: "finalization-acceptance-" + suffix, Version: 1,
		PrimaryMetric:   domainExperiment.SelectionMetricTotalReturnPercent,
		Direction:       domainExperiment.SelectionMaximize,
		MinTrainSamples: 1, MinValidationSamples: 1,
	}, []domainExperiment.TrialSelectionEvidence{{
		TrialID: trial.ID, Ordinal: trial.Ordinal, ParameterFingerprint: trial.ParameterFingerprint,
		Status: domainExperiment.TrialSucceeded, Train: &train, Validation: &validation,
	}})
	if err != nil {
		t.Fatalf("build second frozen selection artifact: %v", err)
	}
	selections, err := database.NewExperimentSelectionRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if created, err := selections.Store(ctx, base.experimentID, artifact, base.now.Add(5*time.Minute)); err != nil || !created {
		t.Fatalf("persist second frozen selection: created=%v err=%v", created, err)
	}
	executionService, err := NewTestPartitionExecutionService(pool)
	if err != nil {
		t.Fatal(err)
	}
	execution, created, err := executionService.Create(ctx, TestPartitionExecutionRequest{
		ExperimentID: base.experimentID, ArtifactFingerprint: artifact.Fingerprint,
		CreatedAt: base.now.Add(5 * time.Minute),
	})
	if err != nil || !created {
		t.Fatalf("persist second final-test execution: created=%v err=%v", created, err)
	}

	workerID := "test-finalization-" + suffix + "-" + base.experimentID
	job, err := base.queue.Enqueue(ctx, jobs.EnqueueRequest{
		JobType: TestPartitionExecuteJobType, SchemaVersion: TestPartitionExecuteJobSchema,
		Payload:       map[string]any{"experiment_id": base.experimentID, "test_partition_execution_id": execution.ID},
		CorrelationID: base.experimentID, IdempotencyKey: "test-finalization:" + suffix + ":" + execution.ID,
		Priority: 32767, MaxAttempts: 3, AvailableAt: base.now.Add(-time.Minute),
	})
	if err != nil {
		t.Fatal(err)
	}
	claimed, err := base.queue.Claim(ctx, jobs.ClaimOptions{WorkerID: workerID, LeaseDuration: time.Minute})
	if err != nil || claimed.ID != job.ID {
		t.Fatalf("claim second final-test queue job: claimed=%s err=%v", claimed.ID, err)
	}
	startService, err := NewTestPartitionStartService(pool)
	if err != nil {
		t.Fatal(err)
	}
	start, err := startService.Start(ctx, TestPartitionStartRequest{
		ExperimentID: base.experimentID, ArtifactFingerprint: artifact.Fingerprint,
		TestPartitionExecutionID: execution.ID, JobID: job.ID,
		WorkerID: workerID, StartedAt: base.now.Add(6 * time.Minute),
	})
	if err != nil {
		t.Fatalf("start second final-test M13 run: %v", err)
	}
	return testPartitionFinalizationFixture{
		experimentID: base.experimentID, plan: base.plan, artifact: artifact,
		execution: execution, queue: base.queue, job: job, workerID: workerID,
		start: start, now: base.now,
	}
}


func rewriteComparisonEvidenceForAcceptance(
	t *testing.T,
	ctx context.Context,
	pool *pgxpool.Pool,
	original database.TestPartitionEvidenceArtifact,
	field string,
	value string,
	recomputeDigest bool,
) database.TestPartitionEvidenceArtifact {
	t.Helper()
	var payload map[string]json.RawMessage
	if err := json.Unmarshal(original.Payload, &payload); err != nil {
		t.Fatal(err)
	}
	encodedValue, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	payload[field] = encodedValue
	encodedPayload, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	artifact := original
	artifact.Payload = encodedPayload
	switch field {
	case "input_fingerprint":
		artifact.InputFingerprint = value
	case "result_fingerprint":
		artifact.ResultFingerprint = value
	}
	if recomputeDigest {
		sum := sha256.Sum256(encodedPayload)
		artifact.SHA256 = hex.EncodeToString(sum[:])
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	if _, err := tx.Exec(ctx, `ALTER TABLE cip.experiment_test_partition_evidence_artifacts DISABLE TRIGGER USER`); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, `UPDATE cip.experiment_test_partition_evidence_artifacts
		SET input_fingerprint=$2, result_fingerprint=$3, evidence_payload=$4::jsonb, evidence_sha256=$5
		WHERE test_partition_execution_id=$1`,
		artifact.ExecutionID, artifact.InputFingerprint, artifact.ResultFingerprint,
		string(artifact.Payload), artifact.SHA256); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, `ALTER TABLE cip.experiment_test_partition_evidence_artifacts ENABLE TRIGGER USER`); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	return artifact
}

func restoreComparisonEvidenceForAcceptance(
	t *testing.T,
	ctx context.Context,
	pool *pgxpool.Pool,
	artifact database.TestPartitionEvidenceArtifact,
) {
	t.Helper()
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	if _, err := tx.Exec(ctx, `ALTER TABLE cip.experiment_test_partition_evidence_artifacts DISABLE TRIGGER USER`); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, `UPDATE cip.experiment_test_partition_evidence_artifacts
		SET input_fingerprint=$2, result_fingerprint=$3, evidence_payload=$4::jsonb, evidence_sha256=$5
		WHERE test_partition_execution_id=$1`,
		artifact.ExecutionID, artifact.InputFingerprint, artifact.ResultFingerprint,
		string(artifact.Payload), artifact.SHA256); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, `ALTER TABLE cip.experiment_test_partition_evidence_artifacts ENABLE TRIGGER USER`); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
}

func persistComparisonManifestMutationForAcceptance(
	t *testing.T,
	ctx context.Context,
	pool *pgxpool.Pool,
	manifest domainBacktest.BacktestRunManifest,
) {
	t.Helper()
	payload, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	if _, err := tx.Exec(ctx, `ALTER TABLE cip.backtest_runs DISABLE TRIGGER USER`); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, `UPDATE cip.backtest_runs SET input_fingerprint=$2, manifest=$3::jsonb WHERE run_id=$1`,
		manifest.RunID, manifest.InputFingerprint, string(payload)); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, `ALTER TABLE cip.backtest_runs ENABLE TRIGGER USER`); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
}
