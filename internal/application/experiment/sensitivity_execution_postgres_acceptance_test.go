package experiment

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	domainBacktest "github.com/Fatih918/crypto-tools/internal/backtest"
	domain "github.com/Fatih918/crypto-tools/internal/experiment"
	"github.com/Fatih918/crypto-tools/internal/jobs"
	"github.com/Fatih918/crypto-tools/internal/platform/database"
	"github.com/Fatih918/crypto-tools/internal/strategy"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type sensitivityAcceptanceQueue interface {
	EnqueueInTx(context.Context, pgx.Tx, jobs.EnqueueRequest) (jobs.Job, error)
	Get(context.Context, string) (jobs.Job, error)
}

type sensitivityAcceptanceQueueStub struct {
	delegate sensitivityAcceptanceQueue
	err      error
}

func (q sensitivityAcceptanceQueueStub) EnqueueInTx(ctx context.Context, tx pgx.Tx, request jobs.EnqueueRequest) (jobs.Job, error) {
	if q.err != nil {
		return jobs.Job{}, q.err
	}
	return q.delegate.EnqueueInTx(ctx, tx, request)
}

func (q sensitivityAcceptanceQueueStub) Get(ctx context.Context, id string) (jobs.Job, error) {
	return q.delegate.Get(ctx, id)
}

func TestSensitivityCandidateDispatchAndWorkerLifecyclePostgresAcceptance(t *testing.T) {
	pool := openExperimentSubmissionDatabase(t)
	isolateValidationQueueClaims(t, pool)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	experimentID, plan, definition, sensitivity, split := createSensitivityLifecycleFixture(t, ctx, pool)
	cleanupValidationQueueJobs(t, pool, experimentID)
	queue, err := jobs.NewRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	dispatch, err := NewPostgresSensitivityCandidateDispatchService(pool, jobs.DefaultMaxPendingJobs, sensitivityAcceptanceResolver{definition: definition})
	if err != nil {
		t.Fatal(err)
	}
	createdAt := time.Now().UTC().Add(-time.Minute).Truncate(time.Microsecond)
	request := SensitivityCandidateDispatchRequest{
		ExperimentID: experimentID, SensitivityFingerprint: sensitivity.Fingerprint,
		CandidateID: sensitivity.Candidates[0].ID, CreatedAt: createdAt, MaxAttempts: 3,
	}

	// Queue-full admission must persist a failed attempt without leaving a job.
	dispatch.queue = sensitivityAcceptanceQueueStub{delegate: queue, err: jobs.ErrQueueFull}
	failed, err := dispatch.Submit(ctx, request)
	if !errors.Is(err, jobs.ErrQueueFull) {
		t.Fatalf("queue-full dispatch error=%v, want jobs.ErrQueueFull", err)
	}
	if failed.Attempt != 1 || failed.Job.ID != "" {
		t.Fatalf("queue-full dispatch result=%+v, want failed attempt 1 without a job", failed)
	}
	assertSensitivityAttemptHistory(t, ctx, pool, experimentID, sensitivity, request.CandidateID, 1, "failed", "")
	// Privileged storage corruption that creates an attempt-number gap must be
	// detected before another queue admission can be appended.
	if err := rewriteSensitivityAttemptNumberForAcceptance(ctx, pool, experimentID, sensitivity.Fingerprint, request.CandidateID, 2); err != nil {
		t.Fatalf("create dispatch attempt gap: %v", err)
	}
	if _, err := dispatch.Submit(ctx, request); !errors.Is(err, database.ErrInvalidSensitivityRecord) {
		t.Fatalf("corrupt attempt sequence error=%v, want ErrInvalidSensitivityRecord", err)
	}
	if err := rewriteSensitivityAttemptNumberForAcceptance(ctx, pool, experimentID, sensitivity.Fingerprint, request.CandidateID, 1); err != nil {
		t.Fatalf("restore contiguous attempt history: %v", err)
	}
	var failedQueueJobs int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM cip.compute_jobs
		WHERE job_type=$1 AND correlation_id=$2`, SensitivityCandidateExecuteJobType, experimentID).Scan(&failedQueueJobs); err != nil {
		t.Fatal(err)
	}
	if failedQueueJobs != 0 {
		t.Fatalf("queue-full admission persisted %d queue jobs, want 0", failedQueueJobs)
	}

	// A subsequent admission is attempt 2; accepted replay must return the
	// original queue job and must not append another attempt.
	dispatch.queue = queue
	request.CreatedAt = time.Now().UTC().Add(-time.Second).Truncate(time.Microsecond)
	accepted, err := dispatch.Submit(ctx, request)
	if err != nil {
		t.Fatalf("dispatch candidate after queue capacity recovers: %v", err)
	}
	if !accepted.Created || accepted.Attempt != 2 || accepted.Job.ID == "" ||
		!validSensitivityCandidateQueueBinding(accepted.Job, experimentID, sensitivity.Fingerprint, request.CandidateID, 2) {
		t.Fatalf("accepted dispatch has invalid immutable queue binding: %+v", accepted)
	}
	replayed, err := dispatch.Submit(ctx, request)
	if err != nil {
		t.Fatalf("replay accepted candidate dispatch: %v", err)
	}
	if replayed.Created || replayed.Job.ID != accepted.Job.ID || replayed.Attempt != accepted.Attempt {
		t.Fatalf("accepted replay created duplicate work: first=%+v replay=%+v", accepted, replayed)
	}
	assertSensitivityAttemptHistory(t, ctx, pool, experimentID, sensitivity, request.CandidateID, 2, "accepted", accepted.Job.ID)

	startService, err := NewPostgresSensitivityCandidateStartService(pool, sensitivityAcceptanceResolver{definition: definition})
	if err != nil {
		t.Fatal(err)
	}
	finalizer, err := NewSensitivityCandidateFinalizationService(pool)
	if err != nil {
		t.Fatal(err)
	}

	// A worker that does not own the queue lease cannot create a run binding.
	if _, err := startService.Start(ctx, SensitivityCandidateStartRequest{
		ExperimentID: experimentID, SensitivityFingerprint: sensitivity.Fingerprint,
		CandidateID: request.CandidateID, JobID: accepted.Job.ID, WorkerID: "wrong-worker",
		QueueAttempt: 1, StartedAt: time.Now().UTC(),
	}); err == nil {
		t.Fatal("candidate start accepted a worker without the active queue lease")
	}
	var prematureBindings int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM cip.experiment_parameter_sensitivity_execution_runs
		WHERE experiment_id=$1 AND sensitivity_fingerprint=$2 AND candidate_id=$3`,
		experimentID, sensitivity.Fingerprint, request.CandidateID).Scan(&prematureBindings); err != nil {
		t.Fatal(err)
	}
	if prematureBindings != 0 {
		t.Fatalf("invalid lease created %d candidate run bindings, want 0", prematureBindings)
	}

	// Retry and lease reclaim must reuse the exact same immutable M13 run.
	firstLease := claimSensitivityCandidate(t, ctx, queue, accepted.Job.ID, "sensitivity-worker-one")
	firstStart := startSensitivityCandidate(t, ctx, startService, experimentID, sensitivity.Fingerprint, accepted.Manifest.CandidateID, accepted, firstLease, "sensitivity-worker-one")
	if firstStart.ReusedExistingRun {
		t.Fatal("first lease unexpectedly reused a pre-existing candidate run")
	}
	assertSensitivityRunRange(t, ctx, pool, firstStart.BacktestRunID, sensitivity.ValidationRange, plan.BaseInput.Range, split)

	retryStatus, err := finalizer.FinalizeFailure(ctx, SensitivityCandidateFailureRequest{
		ExperimentID: experimentID, SensitivityFingerprint: sensitivity.Fingerprint,
		CandidateID: request.CandidateID, ExecutionID: firstStart.ExecutionID,
		JobID: firstLease.ID, BacktestRunID: firstStart.BacktestRunID,
		WorkerID: "sensitivity-worker-one", QueueAttempt: firstLease.Attempts,
		OccurredAt: time.Now().UTC(), Failure: jobs.JobError{
			Code: "TEMPORARY_DATA_UNAVAILABLE", Message: "temporary fixture read failure", Retryable: true,
		}, RetryDelay: time.Second,
	})
	if err != nil || retryStatus != "queued" {
		t.Fatalf("retryable failure transition=(%q,%v), want queued", retryStatus, err)
	}
	if _, err := pool.Exec(ctx, "UPDATE cip.compute_jobs SET available_at=NOW()-INTERVAL '1 second' WHERE id=$1", firstLease.ID); err != nil {
		t.Fatal(err)
	}
	secondLease := claimSensitivityCandidate(t, ctx, queue, accepted.Job.ID, "sensitivity-worker-two")
	secondStart := startSensitivityCandidate(t, ctx, startService, experimentID, sensitivity.Fingerprint, accepted.Manifest.CandidateID, accepted, secondLease, "sensitivity-worker-two")
	if secondStart.BacktestRunID != firstStart.BacktestRunID || !secondStart.ReusedExistingRun {
		t.Fatalf("lease reclaim changed candidate-to-run binding: first=%+v second=%+v", firstStart, secondStart)
	}
	finalizeSensitivityCandidateSuccess(t, ctx, pool, finalizer, secondStart, secondLease, "sensitivity-worker-two")

	// Candidate sample evidence must be reconstructed from the immutable
	// successful run and M13 result, then persisted and integrity-read.
	sampleEvidence, err := database.NewExperimentParameterSensitivitySampleEvidenceRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	evidence, created, err := sampleEvidence.Store(ctx, experimentID, sensitivity.Fingerprint,
		request.CandidateID, definition, time.Now().UTC().Truncate(time.Microsecond))
	if err != nil || !created {
		t.Fatalf("persist candidate sample evidence=(created:%v, err:%v), want (true,nil)", created, err)
	}
	if evidence.RunID != secondStart.BacktestRunID ||
		evidence.InputFingerprint != secondStart.InputFingerprint ||
		evidence.CandidateID != request.CandidateID {
		t.Fatalf("candidate sample evidence is not bound to successful execution: %+v", evidence)
	}
	loadedEvidence, err := sampleEvidence.Get(ctx, experimentID, sensitivity.Fingerprint, request.CandidateID, definition)
	if err != nil || loadedEvidence.Fingerprint != evidence.Fingerprint {
		t.Fatalf("integrity-read candidate sample evidence=(%+v,%v)", loadedEvidence, err)
	}
	replayedEvidence, created, err := sampleEvidence.Store(ctx, experimentID, sensitivity.Fingerprint,
		request.CandidateID, definition, time.Now().UTC().Truncate(time.Microsecond))
	if err != nil || created || replayedEvidence.Fingerprint != evidence.Fingerprint {
		t.Fatalf("idempotent candidate sample evidence replay=(created:%v, err:%v)", created, err)
	}

	// A separate candidate exercises permanent failure without sharing a run.
	permanentCandidate := sensitivity.Candidates[1]
	permanentDispatch := dispatchSensitivityCandidate(t, ctx, dispatch, experimentID, sensitivity, permanentCandidate.ID)
	permanentLease := claimSensitivityCandidate(t, ctx, queue, permanentDispatch.Job.ID, "sensitivity-worker-permanent")
	permanentStart := startSensitivityCandidate(t, ctx, startService, experimentID, sensitivity.Fingerprint, permanentCandidate.ID, permanentDispatch, permanentLease, "sensitivity-worker-permanent")
	status, err := finalizer.FinalizeFailure(ctx, SensitivityCandidateFailureRequest{
		ExperimentID: experimentID, SensitivityFingerprint: sensitivity.Fingerprint,
		CandidateID: permanentCandidate.ID, ExecutionID: permanentStart.ExecutionID,
		JobID: permanentLease.ID, BacktestRunID: permanentStart.BacktestRunID,
		WorkerID: "sensitivity-worker-permanent", QueueAttempt: permanentLease.Attempts,
		OccurredAt: time.Now().UTC(), Failure: jobs.JobError{
			Code: "PERMANENT_FIXTURE_FAILURE", Message: "deterministic permanent fixture failure", Retryable: false,
		},
	})
	if err != nil || status != "failed" {
		t.Fatalf("permanent failure transition=(%q,%v), want failed", status, err)
	}
	assertSensitivityQueueAndRunStatus(t, ctx, queue, pool, permanentLease.ID, permanentStart.BacktestRunID, "failed")

	// Cancellation requested while running takes precedence over retryability.
	cancelCandidate := sensitivity.Candidates[2]
	cancelDispatch := dispatchSensitivityCandidate(t, ctx, dispatch, experimentID, sensitivity, cancelCandidate.ID)
	cancelLease := claimSensitivityCandidate(t, ctx, queue, cancelDispatch.Job.ID, "sensitivity-worker-cancel")
	cancelStart := startSensitivityCandidate(t, ctx, startService, experimentID, sensitivity.Fingerprint, cancelCandidate.ID, cancelDispatch, cancelLease, "sensitivity-worker-cancel")
	if _, err := pool.Exec(ctx, "UPDATE cip.compute_jobs SET cancel_requested_at=NOW() WHERE id=$1", cancelLease.ID); err != nil {
		t.Fatal(err)
	}
	cancelStatus, err := finalizer.FinalizeFailure(ctx, SensitivityCandidateFailureRequest{
		ExperimentID: experimentID, SensitivityFingerprint: sensitivity.Fingerprint,
		CandidateID: cancelCandidate.ID, ExecutionID: cancelStart.ExecutionID,
		JobID: cancelLease.ID, BacktestRunID: cancelStart.BacktestRunID,
		WorkerID: "sensitivity-worker-cancel", QueueAttempt: cancelLease.Attempts,
		OccurredAt: time.Now().UTC(), Failure: jobs.JobError{
			Code: "CANCEL_REQUESTED", Message: "cancellation must win over retry", Retryable: true,
		}, RetryDelay: time.Second,
	})
	if err != nil || cancelStatus != "cancelled" {
		t.Fatalf("cancellation transition=(%q,%v), want cancelled", cancelStatus, err)
	}
	assertSensitivityQueueAndRunStatus(t, ctx, queue, pool, cancelLease.ID, cancelStart.BacktestRunID, "cancelled")

	var successEvents, retryEvents, failureEvents, cancellationEvents int
	if err := pool.QueryRow(ctx, `SELECT
		COUNT(*) FILTER (WHERE event_type='succeeded'),
		COUNT(*) FILTER (WHERE event_type='retry_scheduled'),
		COUNT(*) FILTER (WHERE event_type='failed'),
		COUNT(*) FILTER (WHERE event_type='cancelled')
		FROM cip.experiment_parameter_sensitivity_execution_events WHERE experiment_id=$1`, experimentID).
		Scan(&successEvents, &retryEvents, &failureEvents, &cancellationEvents); err != nil {
		t.Fatal(err)
	}
	if successEvents != 1 || retryEvents != 1 || failureEvents != 1 || cancellationEvents != 1 {
		t.Fatalf("lifecycle event counts success/retry/failure/cancel=(%d,%d,%d,%d), want (1,1,1,1)",
			successEvents, retryEvents, failureEvents, cancellationEvents)
	}

	// Resolve the complete candidate family against persisted dispatch,
	// lifecycle, immutable M13 run, and result evidence. This covers a retry
	// followed by success, permanent failure, cancellation, and a candidate
	// that was never dispatched.
	lineageRepository, err := database.NewExperimentResearchTrialLineageRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	lineage, err := lineageRepository.ResolveSensitivityTrialLineage(ctx, experimentID, definition)
	if err != nil {
		t.Fatalf("resolve persisted sensitivity trial lineage: %v", err)
	}
	if lineage.TrialsConsidered != len(sensitivity.Candidates) ||
		lineage.SuccessfulTrials != 1 || lineage.FailedTrials != 2 ||
		lineage.UnresolvedTrials != len(sensitivity.Candidates)-3 || lineage.Complete {
		t.Fatalf("resolved sensitivity lineage=%+v, want considered=%d successful=1 failed=2 unresolved=%d complete=false",
			lineage, len(sensitivity.Candidates), len(sensitivity.Candidates)-3)
	}
}

type sensitivityAcceptanceResolver struct{ definition strategy.Definition }

func (r sensitivityAcceptanceResolver) Resolve(identity domainBacktest.StrategyIdentity) (strategy.Definition, error) {
	if identity != r.definition.Identity {
		return strategy.Definition{}, fmt.Errorf("unknown test strategy identity %s", identity.ID)
	}
	return r.definition, nil
}

func createSensitivityLifecycleFixture(t *testing.T, ctx context.Context, pool *pgxpool.Pool) (string, domain.Plan, strategy.Definition, domain.ParameterSensitivityPlan, domain.LeakageSafeSplit) {
	t.Helper()
	minWindow, maxWindow := 1.0, 10.0
	minThreshold, maxThreshold := 0.1, 5.0
	definition := strategy.Definition{
		Identity: domainBacktest.StrategyIdentity{ID: "cip.test.sensitivity-lifecycle", Version: 1},
		Name:     "Sensitivity Lifecycle Test", Hypothesis: "Exercise immutable candidate execution lifecycle.",
		MarketTypes: []string{"spot"}, Directions: []string{"long"}, Timeframes: []string{"1h"},
		Parameters: []strategy.ParameterDefinition{
			{Name: "window", Type: strategy.ParameterInteger, Required: true, Minimum: &minWindow, Maximum: &maxWindow},
			{Name: "threshold", Type: strategy.ParameterNumber, Required: true, Minimum: &minThreshold, Maximum: &maxThreshold},
		},
		RequiredData:       []strategy.DataRequirement{{ID: "ohlcv", Description: "Finalized OHLCV", Finality: "finalized", Quality: "trusted"}},
		SignalAvailability: "After confirmation.", EntrySemantics: "Next open.",
		StopSemantics: "Structural.", InvalidationSemantics: "Structure invalidation.",
		ExitSemantics: "Fixed risk multiple.", UnsupportedBehavior: "Reject unsupported inputs.",
		ImplementationID: "cip.test.sensitivity-lifecycle.v1",
	}
	experimentID := submissionUUID(t)
	input := domainBacktest.BacktestReproducibilityInput{
		Strategy:       domainBacktest.StrategyConfiguration{Identity: definition.Identity, ImplementationID: definition.ImplementationID, Parameters: json.RawMessage(`{}`)},
		Dataset:        domainBacktest.DatasetIdentity{ID: "sensitivity-lifecycle-" + experimentID, ProviderID: "binance", Fingerprint: domainBacktest.FingerprintDataset([]byte(experimentID))},
		Scopes:         []domainBacktest.InstrumentScope{{InstrumentID: "BTCUSDT", VenueID: "binance", MarketType: "spot", Timeframe: "1h"}},
		Range:          domainBacktest.EvaluationRange{Start: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), End: time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)},
		UniversePolicy: "fixed-universe-v1", Execution: domainBacktest.DefaultExecutionPolicy(),
		Portfolio: domainBacktest.PortfolioConfig{
			QuoteCurrency: "USDT", InitialCash: "10000", MaxOpenPositions: 1,
			Sizing: domainBacktest.PositionSizingPolicy{Method: "fixed_risk", RiskBudgetBPS: 100, MaxNotionalBPS: 10000, QuantityStep: "0.000001", MinimumQuantity: "0.000001"},
		},
		TradingCosts: domainBacktest.DefaultTradingCostPolicy(), CarryCosts: domainBacktest.DefaultCarryCostPolicy(),
		EngineVersion: domainBacktest.BacktestEngineVersionV1, Performance: domainBacktest.DefaultPerformancePolicy(),
	}
	plan, err := domain.BuildPlan(definition, input, []domain.ParameterGridDimension{
		{Name: "window", Values: []json.RawMessage{json.RawMessage("3"), json.RawMessage("5")}},
		{Name: "threshold", Values: []json.RawMessage{json.RawMessage("1.0"), json.RawMessage("2.0")}},
	}, 100, domain.DefaultResourceLimits())
	if err != nil {
		t.Fatalf("build sensitivity parent plan: %v", err)
	}
	source, err := domain.BuildChronologicalSplit(plan.DatasetFingerprint, plan.BaseInput.Range, plan.BaseInput.Scopes, domain.DefaultSplitRatios())
	if err != nil {
		t.Fatalf("build leakage-safe split: %v", err)
	}
	split, err := domain.ApplyPurgeEmbargo(source, domain.PurgeEmbargoPolicy{PurgeDuration: time.Hour, EmbargoDuration: time.Hour})
	if err != nil {
		t.Fatalf("apply purge/embargo: %v", err)
	}
	policy := domain.SelectionPolicy{ID: "sensitivity-lifecycle-selection", Version: 1, PrimaryMetric: domain.SelectionMetricTotalReturnPercent, Direction: domain.SelectionMaximize, MinTrainSamples: 1, MinValidationSamples: 1}
	plans, err := database.NewExperimentRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	createdAt := time.Now().UTC().Add(-2 * time.Hour).Truncate(time.Microsecond)
	if err := plans.Create(ctx, experimentID, plan, createdAt); err != nil {
		t.Fatalf("persist immutable sensitivity parent plan: %v", err)
	}
	executionFingerprint := testStartExecutionAssumptionsFingerprint(t, plan.BaseInput)
	candidates := make([]domain.TrialSelectionEvidence, 0, len(plan.Trials))
	for _, trial := range plan.Trials {
		candidates = append(candidates, domain.TrialSelectionEvidence{
			TrialID: trial.ID, Ordinal: trial.Ordinal, ParameterFingerprint: trial.ParameterFingerprint,
			Status: domain.TrialFailed, FailureReason: "not selected by lifecycle fixture",
		})
	}
	trial := plan.Trials[0]
	train := createTestStartSelectionEvidence(t, ctx, pool, experimentID, plan, split, trial, domain.PartitionTrain, executionFingerprint, "a")
	validation := createTestStartSelectionEvidence(t, ctx, pool, experimentID, plan, split, trial, domain.PartitionValidation, executionFingerprint, "b")
	candidates[0] = domain.TrialSelectionEvidence{
		TrialID: trial.ID, Ordinal: trial.Ordinal, ParameterFingerprint: trial.ParameterFingerprint,
		Status: domain.TrialSucceeded, Train: &train, Validation: &validation,
	}
	artifact, err := domain.BuildSelectionArtifact(plan, split, policy, candidates)
	if err != nil {
		t.Fatalf("build selected M14 validation artifact: %v", err)
	}
	selections, err := database.NewExperimentSelectionRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if created, err := selections.Store(ctx, experimentID, artifact, createdAt.Add(time.Minute)); err != nil || !created {
		t.Fatalf("persist selected M14 artifact=(%v,%v)", created, err)
	}
	sensitivity, err := domain.BuildParameterSensitivityPlan(plan, artifact, definition, []domain.ParameterSensitivityDimension{
		{Name: "window", Step: "1"}, {Name: "threshold", Step: "0.1"},
	})
	if err != nil {
		t.Fatalf("build M15 sensitivity candidate set: %v", err)
	}
	sensitivityRepository, err := database.NewExperimentParameterSensitivityRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if created, err := sensitivityRepository.Store(ctx, experimentID, sensitivity, definition, createdAt.Add(2*time.Minute)); err != nil || !created {
		t.Fatalf("persist immutable M15 sensitivity plan=(%v,%v)", created, err)
	}
	if len(sensitivity.Candidates) < 3 {
		t.Fatalf("fixture produced %d candidates, want at least 3 for lifecycle outcomes", len(sensitivity.Candidates))
	}
	return experimentID, plan, definition, sensitivity, split
}

func assertSensitivityAttemptHistory(t *testing.T, ctx context.Context, pool interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, experimentID string, sensitivity domain.ParameterSensitivityPlan, candidateID string, wantCount int, wantOutcome, wantJobID string) {
	t.Helper()
	var count int
	var outcome, jobID string
	if err := pool.QueryRow(ctx, `SELECT COUNT(*),
		COALESCE((SELECT outcome FROM cip.experiment_parameter_sensitivity_execution_attempts
			WHERE experiment_id=$1 AND sensitivity_fingerprint=$2 AND candidate_id=$3 ORDER BY attempt_number DESC LIMIT 1),''),
		COALESCE((SELECT job_id::text FROM cip.experiment_parameter_sensitivity_execution_attempts
			WHERE experiment_id=$1 AND sensitivity_fingerprint=$2 AND candidate_id=$3 ORDER BY attempt_number DESC LIMIT 1),'')
		FROM cip.experiment_parameter_sensitivity_execution_attempts
		WHERE experiment_id=$1 AND sensitivity_fingerprint=$2 AND candidate_id=$3`,
		experimentID, sensitivity.Fingerprint, candidateID).Scan(&count, &outcome, &jobID); err != nil {
		t.Fatal(err)
	}
	if count != wantCount || outcome != wantOutcome || jobID != wantJobID {
		t.Fatalf("attempt history count/outcome/job=(%d,%q,%q), want (%d,%q,%q)", count, outcome, jobID, wantCount, wantOutcome, wantJobID)
	}
}

func dispatchSensitivityCandidate(t *testing.T, ctx context.Context, service *SensitivityCandidateDispatchService, experimentID string, sensitivity domain.ParameterSensitivityPlan, candidateID string) SensitivityCandidateDispatch {
	t.Helper()
	result, err := service.Submit(ctx, SensitivityCandidateDispatchRequest{
		ExperimentID: experimentID, SensitivityFingerprint: sensitivity.Fingerprint,
		CandidateID: candidateID, CreatedAt: time.Now().UTC().Add(-time.Second), MaxAttempts: 3,
	})
	if err != nil {
		t.Fatalf("dispatch sensitivity candidate %s: %v", candidateID, err)
	}
	return result
}

func claimSensitivityCandidate(t *testing.T, ctx context.Context, queue *jobs.Repository, expectedJobID, workerID string) jobs.Job {
	t.Helper()
	lease, err := queue.Claim(ctx, jobs.ClaimOptions{WorkerID: workerID, LeaseDuration: 30 * time.Second})
	if err != nil {
		t.Fatalf("claim candidate job %s: %v", expectedJobID, err)
	}
	if lease.ID != expectedJobID {
		t.Fatalf("claimed job %s, want candidate job %s", lease.ID, expectedJobID)
	}
	return lease
}

func startSensitivityCandidate(t *testing.T, ctx context.Context, service *SensitivityCandidateStartService, experimentID, sensitivityFingerprint, candidateID string, dispatch SensitivityCandidateDispatch, lease jobs.Job, workerID string) SensitivityCandidateStart {
	t.Helper()
	started, err := service.Start(ctx, SensitivityCandidateStartRequest{
		ExperimentID: experimentID, SensitivityFingerprint: sensitivityFingerprint,
		CandidateID: candidateID, JobID: lease.ID, WorkerID: workerID,
		QueueAttempt: lease.Attempts, StartedAt: time.Now().UTC(),
	})
	if err != nil {
		t.Fatalf("start candidate %s under lease: %v", dispatch.Manifest.CandidateID, err)
	}
	return started
}

func assertSensitivityRunRange(t *testing.T, ctx context.Context, pool interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, runID string, expected, parent domainBacktest.EvaluationRange, split domain.LeakageSafeSplit) {
	t.Helper()
	var payload string
	if err := pool.QueryRow(ctx, "SELECT manifest::text FROM cip.backtest_runs WHERE run_id=$1", runID).Scan(&payload); err != nil {
		t.Fatal(err)
	}
	var manifest domainBacktest.BacktestRunManifest
	if err := json.Unmarshal([]byte(payload), &manifest); err != nil {
		t.Fatal(err)
	}
	if manifest.Input.Range != expected || manifest.Input.Range == parent {
		t.Fatalf("candidate run range=%+v, expected validation-only %+v and not parent/final-test", manifest.Input.Range, expected)
	}
	for _, partition := range split.Partitions {
		if partition.Name == domain.PartitionTest && manifest.Input.Range == partition.UsableRange {
			t.Fatalf("candidate run accessed final-test partition range %+v", partition.UsableRange)
		}
	}
}

func finalizeSensitivityCandidateSuccess(t *testing.T, ctx context.Context, pool *pgxpool.Pool, finalizer *SensitivityCandidateFinalizationService, started SensitivityCandidateStart, lease jobs.Job, workerID string) {
	t.Helper()
	runs, err := database.NewBacktestRunRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	run, err := runs.Get(ctx, started.BacktestRunID)
	if err != nil {
		t.Fatalf("read immutable candidate M13 run: %v", err)
	}
	input := run.Input
	initial := input.Portfolio.InitialCash
	simulation := domainBacktest.PortfolioSimulationResult{
		RunID: started.BacktestRunID, DatasetFingerprint: input.Dataset.Fingerprint,
		TradingCosts: input.TradingCosts, CarryCosts: input.CarryCosts,
		CarryRecords: []domainBacktest.PortfolioCarryRecord{}, Trades: []domainBacktest.TradeRecord{},
		Equity: []domainBacktest.PortfolioEquityPoint{
			{At: input.Range.Start, Cash: initial, Equity: initial, OpenPositions: 0},
			{At: input.Range.End, Cash: initial, Equity: initial, OpenPositions: 0},
		},
		Rejections: []domainBacktest.PortfolioOrderRejection{},
	}
	metrics, err := domainBacktest.CalculatePerformanceMetrics(domainBacktest.PerformanceMetricsRequest{
		Policy: input.Performance, InitialEquity: initial,
		EvaluationStart: input.Range.Start, EvaluationEnd: input.Range.End, Simulation: simulation,
	})
	if err != nil {
		t.Fatalf("calculate deterministic candidate metrics: %v", err)
	}
	if err := finalizer.FinalizeSuccess(ctx, SensitivityCandidateSuccessRequest{
		ExperimentID: started.ExperimentID, SensitivityFingerprint: started.SensitivityFingerprint,
		CandidateID: started.CandidateID, ExecutionID: started.ExecutionID,
		JobID: lease.ID, BacktestRunID: started.BacktestRunID, WorkerID: workerID,
		QueueAttempt: lease.Attempts, FinishedAt: time.Now().UTC(),
		Simulation: simulation, Metrics: metrics,
	}); err != nil {
		t.Fatalf("atomically finalize sensitivity candidate success: %v", err)
	}
	job, err := jobs.NewRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	persisted, err := job.Get(ctx, lease.ID)
	if err != nil || persisted.Status != "succeeded" {
		t.Fatalf("successful candidate queue state=(%+v,%v), want succeeded", persisted, err)
	}
	if run.Status != domainBacktest.BacktestRunRunning {
		t.Fatalf("candidate run was not running before finalization: %s", run.Status)
	}
	persistedRun, err := runs.Get(ctx, started.BacktestRunID)
	if err != nil || persistedRun.Status != domainBacktest.BacktestRunSucceeded {
		t.Fatalf("successful candidate run state=(%+v,%v), want succeeded", persistedRun, err)
	}
	results, err := database.NewBacktestResultRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	summary, err := results.ReadSummary(ctx, started.BacktestRunID)
	if err != nil || summary.ResultFingerprint == "" {
		t.Fatalf("candidate result evidence=(%+v,%v), want immutable result fingerprint", summary, err)
	}
}

func assertSensitivityQueueAndRunStatus(t *testing.T, ctx context.Context, queue *jobs.Repository, pool *pgxpool.Pool, jobID, runID, want string) {
	t.Helper()
	job, err := queue.Get(ctx, jobID)
	if err != nil {
		t.Fatalf("read candidate queue job %s: %v", jobID, err)
	}
	if job.Status != want {
		t.Fatalf("candidate queue status=%q, want %q", job.Status, want)
	}
	runs, err := database.NewBacktestRunRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	run, err := runs.Get(ctx, runID)
	if err != nil {
		t.Fatalf("read candidate M13 run %s: %v", runID, err)
	}
	var wantRun domainBacktest.BacktestRunStatus
	switch want {
	case "failed":
		wantRun = domainBacktest.BacktestRunFailed
	case "cancelled":
		wantRun = domainBacktest.BacktestRunCancelled
	default:
		t.Fatalf("unsupported expected terminal status %q", want)
	}
	if run.Status != wantRun {
		t.Fatalf("candidate M13 run status=%q, want %q", run.Status, wantRun)
	}
}

func rewriteSensitivityAttemptNumberForAcceptance(ctx context.Context, pool *pgxpool.Pool, experimentID, fingerprint, candidateID string, attempt int) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	if _, err := tx.Exec(ctx, `ALTER TABLE cip.experiment_parameter_sensitivity_execution_attempts
		DISABLE TRIGGER experiment_parameter_sensitivity_execution_attempts_append_only`); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE cip.experiment_parameter_sensitivity_execution_attempts
		SET attempt_number=$1 WHERE experiment_id=$2 AND sensitivity_fingerprint=$3 AND candidate_id=$4`,
		attempt, experimentID, fingerprint, candidateID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `ALTER TABLE cip.experiment_parameter_sensitivity_execution_attempts
		ENABLE TRIGGER experiment_parameter_sensitivity_execution_attempts_append_only`); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
