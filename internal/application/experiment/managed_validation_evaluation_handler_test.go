package experiment

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	domain "github.com/Fatih918/crypto-tools/internal/experiment"
	"github.com/Fatih918/crypto-tools/internal/jobs"
	"github.com/Fatih918/crypto-tools/internal/platform/database"
)

func TestParseValidationEvaluationJobRequiresExactReferenceEnvelope(t *testing.T) {
	valid := jobs.Job{ID: "123e4567-e89b-12d3-a456-426614174000", JobType: ValidationEvaluationExecuteJobType, SchemaVersion: ValidationEvaluationExecuteJobSchema, CorrelationID: "123e4567-e89b-12d3-a456-426614174001", Payload: map[string]any{"experiment_id": "123e4567-e89b-12d3-a456-426614174001", "evaluation_id": "evaluation_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "manifest_schema_version": float64(domain.ValidationEvaluationSchemaVersion)}}
	if _, err := parseValidationEvaluationJob(valid); err != nil {
		t.Fatalf("valid reference envelope rejected: %v", err)
	}
	mutated := valid
	mutated.Payload = map[string]any{"experiment_id": valid.CorrelationID, "evaluation_id": valid.Payload["evaluation_id"], "manifest_schema_version": float64(domain.ValidationEvaluationSchemaVersion), "input": map[string]any{"range": "caller-controlled"}}
	if _, err := parseValidationEvaluationJob(mutated); err == nil {
		t.Fatal("queue envelope with caller-supplied M13 input must be rejected")
	}
	mutated = valid
	mutated.CorrelationID = "different"
	if _, err := parseValidationEvaluationJob(mutated); err == nil {
		t.Fatal("correlation ID mismatch must be rejected")
	}
	mutated = valid
	mutated.Payload = map[string]any{"experiment_id": valid.CorrelationID, "evaluation_id": valid.Payload["evaluation_id"], "manifest_schema_version": float64(99)}
	if _, err := parseValidationEvaluationJob(mutated); err == nil {
		t.Fatal("unknown manifest schema version must be rejected")
	}
}

func TestValidationEvaluationStartPostgresAcceptance(t *testing.T) {
	pool := openExperimentSubmissionDatabase(t)
	isolateValidationQueueClaims(t, pool)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	created := time.Now().UTC().Add(-time.Hour).Truncate(time.Second)
	experimentID := submissionUUID(t)
	cleanupValidationQueueJobs(t, pool, experimentID)
	plan := validationDispatchPlan(t)
	plans, err := database.NewExperimentRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if err := plans.Create(ctx, experimentID, plan, created); err != nil {
		t.Fatalf("create experiment: %v", err)
	}
	validationRepo, err := database.NewExperimentValidationRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	protocol := validationDispatchProtocol(t, plan.BaseInput)
	if _, err := validationRepo.StoreProtocol(ctx, experimentID, protocol, created.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	manifest, err := domain.BuildValidationEvaluationManifest(protocol, domain.ValidationRoleFinalTest, "final_test")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := validationRepo.StoreManifest(ctx, experimentID, protocol.Fingerprint, manifest, created.Add(2*time.Minute)); err != nil {
		t.Fatal(err)
	}
	dispatch, err := NewPostgresValidationEvaluationDispatchService(pool, jobs.DefaultMaxPendingJobs)
	if err != nil {
		t.Fatal(err)
	}
	accepted, err := dispatch.Submit(ctx, ValidationEvaluationDispatchRequest{ExperimentID: experimentID, EvaluationID: manifest.EvaluationID, CreatedAt: created.Add(3 * time.Minute)})
	if err != nil {
		t.Fatalf("dispatch final-test evaluation: %v", err)
	}
	queue, err := jobs.NewRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	firstLease, err := queue.Claim(ctx, jobs.ClaimOptions{WorkerID: "validation-worker-one", LeaseDuration: 30 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	if firstLease.ID != accepted.Job.ID {
		t.Fatalf("claimed job %s, want %s", firstLease.ID, accepted.Job.ID)
	}
	starter, err := NewValidationEvaluationStartService(pool)
	if err != nil {
		t.Fatal(err)
	}
	first, err := starter.Start(ctx, ValidationEvaluationStartRequest{ExperimentID: experimentID, EvaluationID: manifest.EvaluationID, JobID: firstLease.ID, WorkerID: "validation-worker-one", QueueAttempt: firstLease.Attempts, StartedAt: created.Add(4 * time.Minute)})
	if err != nil {
		t.Fatalf("start final-test run: %v", err)
	}
	if first.BacktestRunID == "" || first.ReusedExistingRun {
		t.Fatalf("first start should create one run: %+v", first)
	}
	if _, err := pool.Exec(ctx, "UPDATE cip.experiment_validation_evaluation_runs SET input_fingerprint=$1 WHERE experiment_id=$2 AND evaluation_id=$3", strings.Repeat("0", 64), experimentID, manifest.EvaluationID); err == nil {
		t.Fatal("immutable validation evaluation-to-run binding accepted an update")
	}
	if _, err := pool.Exec(ctx, "DELETE FROM cip.experiment_validation_execution_events WHERE experiment_id=$1 AND evaluation_id=$2 AND event_type='started'", experimentID, manifest.EvaluationID); err == nil {
		t.Fatal("append-only validation execution evidence accepted a delete")
	}

	// Expire the lease to simulate worker loss. The next worker must reuse the
	// persisted evaluation/run binding rather than create a second M13 run.
	if _, err := pool.Exec(ctx, "UPDATE cip.compute_jobs SET lease_expires_at=NOW()-INTERVAL '1 second' WHERE id=$1", firstLease.ID); err != nil {
		t.Fatal(err)
	}
	secondLease, err := queue.Claim(ctx, jobs.ClaimOptions{WorkerID: "validation-worker-two", LeaseDuration: 30 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	second, err := starter.Start(ctx, ValidationEvaluationStartRequest{ExperimentID: experimentID, EvaluationID: manifest.EvaluationID, JobID: secondLease.ID, WorkerID: "validation-worker-two", QueueAttempt: secondLease.Attempts, StartedAt: created.Add(5 * time.Minute)})
	if err != nil {
		t.Fatalf("reclaim final-test run: %v", err)
	}
	if !second.ReusedExistingRun || second.BacktestRunID != first.BacktestRunID {
		t.Fatalf("lease reclaim created a duplicate M13 run: first=%+v second=%+v", first, second)
	}
	var runCount int
	if err := pool.QueryRow(ctx, "SELECT COUNT(*) FROM cip.experiment_validation_evaluation_runs WHERE experiment_id=$1", experimentID).Scan(&runCount); err != nil {
		t.Fatal(err)
	}
	if runCount != 1 {
		t.Fatalf("persisted validation run bindings=%d, want exactly one", runCount)
	}

	// A different protocol fingerprint must not permit a second final-test run
	// for the same experiment.
	alternateWindows := append([]domain.WalkForwardEvaluationWindow(nil), protocol.WalkForward...)
	alternateWindows[0].ID = "wf-01-alternate"
	alternate, err := domain.BuildValidationProtocol(protocol.BaseInput, protocol.Development, protocol.Validation, alternateWindows, protocol.FinalTest)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := validationRepo.StoreProtocol(ctx, experimentID, alternate, created.Add(6*time.Minute)); err != nil {
		t.Fatal(err)
	}
	alternateManifest, err := domain.BuildValidationEvaluationManifest(alternate, domain.ValidationRoleFinalTest, "final_test")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := validationRepo.StoreManifest(ctx, experimentID, alternate.Fingerprint, alternateManifest, created.Add(7*time.Minute)); err != nil {
		t.Fatal(err)
	}
	secondDispatch, err := dispatch.Submit(ctx, ValidationEvaluationDispatchRequest{ExperimentID: experimentID, EvaluationID: alternateManifest.EvaluationID, CreatedAt: created.Add(8 * time.Minute)})
	if err != nil {
		t.Fatalf("dispatch alternate final-test evaluation: %v", err)
	}
	thirdLease, err := queue.Claim(ctx, jobs.ClaimOptions{WorkerID: "validation-worker-three", LeaseDuration: 30 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	if thirdLease.ID != secondDispatch.Job.ID {
		t.Fatalf("claimed job %s, want alternate final-test job %s", thirdLease.ID, secondDispatch.Job.ID)
	}
	_, err = starter.Start(ctx, ValidationEvaluationStartRequest{ExperimentID: experimentID, EvaluationID: alternateManifest.EvaluationID, JobID: thirdLease.ID, WorkerID: "validation-worker-three", QueueAttempt: thirdLease.Attempts, StartedAt: created.Add(9 * time.Minute)})
	if !errors.Is(err, ErrValidationFinalTestClaimed) {
		t.Fatalf("second protocol final-test start error=%v, want ErrValidationFinalTestClaimed", err)
	}
}
