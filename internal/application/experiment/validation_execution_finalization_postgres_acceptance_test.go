package experiment

import (
	"context"
	"testing"
	"time"

	domain "github.com/Fatih918/crypto-tools/internal/experiment"
	"github.com/Fatih918/crypto-tools/internal/jobs"
	"github.com/Fatih918/crypto-tools/internal/platform/database"
)

func TestValidationEvaluationFailureFinalizationPostgresAcceptance(t *testing.T) {
	pool := openExperimentSubmissionDatabase(t)
	if _, err := pool.Exec(context.Background(), "UPDATE cip.compute_jobs SET available_at=NOW()+INTERVAL '1 day' WHERE status='queued'"); err != nil {
		t.Fatalf("isolate validation queue acceptance: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	created := time.Now().UTC().Add(-time.Hour).Truncate(time.Second)
	experimentID := submissionUUID(t)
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
	manifest, err := domain.BuildValidationEvaluationManifest(protocol, domain.ValidationRoleWalkForwardTest, "wf-01")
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
		t.Fatalf("dispatch walk-forward evaluation: %v", err)
	}
	queue, err := jobs.NewRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	starter, err := NewValidationEvaluationStartService(pool)
	if err != nil {
		t.Fatal(err)
	}
	finalizer, err := NewValidationEvaluationFinalizationService(pool)
	if err != nil {
		t.Fatal(err)
	}
	firstLease, err := queue.Claim(ctx, jobs.ClaimOptions{WorkerID: "validation-failure-worker-one", LeaseDuration: 30 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	if firstLease.ID != accepted.Job.ID {
		t.Fatalf("claimed job %s, want %s", firstLease.ID, accepted.Job.ID)
	}
	first, err := starter.Start(ctx, ValidationEvaluationStartRequest{ExperimentID: experimentID, EvaluationID: manifest.EvaluationID, JobID: firstLease.ID, WorkerID: "validation-failure-worker-one", QueueAttempt: firstLease.Attempts, StartedAt: created.Add(4 * time.Minute)})
	if err != nil {
		t.Fatalf("start first lease: %v", err)
	}

	retryStatus, err := finalizer.FinalizeFailure(ctx, ValidationEvaluationFailureRequest{
		ExperimentID: experimentID, EvaluationID: manifest.EvaluationID, JobID: firstLease.ID,
		BacktestRunID: first.BacktestRunID, WorkerID: "validation-failure-worker-one",
		QueueAttempt: firstLease.Attempts, OccurredAt: created.Add(5 * time.Minute),
		Failure:    jobs.JobError{Code: "TEMPORARY_DATA_UNAVAILABLE", Message: "temporary dataset read failure", Retryable: true},
		RetryDelay: time.Second,
	})
	if err != nil || retryStatus != "queued" {
		t.Fatalf("retryable failure status=(%q,%v), want queued", retryStatus, err)
	}
	if _, err := pool.Exec(ctx, "UPDATE cip.compute_jobs SET available_at=NOW()-INTERVAL '1 second' WHERE id=$1", firstLease.ID); err != nil {
		t.Fatal(err)
	}
	secondLease, err := queue.Claim(ctx, jobs.ClaimOptions{WorkerID: "validation-failure-worker-two", LeaseDuration: 30 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	second, err := starter.Start(ctx, ValidationEvaluationStartRequest{ExperimentID: experimentID, EvaluationID: manifest.EvaluationID, JobID: secondLease.ID, WorkerID: "validation-failure-worker-two", QueueAttempt: secondLease.Attempts, StartedAt: created.Add(6 * time.Minute)})
	if err != nil {
		t.Fatalf("start reclaimed lease: %v", err)
	}
	if second.BacktestRunID != first.BacktestRunID || !second.ReusedExistingRun {
		t.Fatalf("retry did not reuse original M13 run: first=%+v second=%+v", first, second)
	}

	if _, err := pool.Exec(ctx, "UPDATE cip.compute_jobs SET cancel_requested_at=NOW() WHERE id=$1", secondLease.ID); err != nil {
		t.Fatal(err)
	}
	cancelStatus, err := finalizer.FinalizeFailure(ctx, ValidationEvaluationFailureRequest{
		ExperimentID: experimentID, EvaluationID: manifest.EvaluationID, JobID: secondLease.ID,
		BacktestRunID: second.BacktestRunID, WorkerID: "validation-failure-worker-two",
		QueueAttempt: secondLease.Attempts, OccurredAt: created.Add(7 * time.Minute),
		Failure:    jobs.JobError{Code: "CANCEL_REQUESTED", Message: "queue cancellation takes precedence", Retryable: true},
		RetryDelay: time.Second,
	})
	if err != nil || cancelStatus != "cancelled" {
		t.Fatalf("requested cancellation status=(%q,%v), want cancelled", cancelStatus, err)
	}
	var runStatus string
	if err := pool.QueryRow(ctx, "SELECT status FROM cip.backtest_run_events WHERE run_id=$1 ORDER BY event_id DESC LIMIT 1", first.BacktestRunID).Scan(&runStatus); err != nil {
		t.Fatal(err)
	}
	if runStatus != "cancelled" {
		t.Fatalf("M13 run status=%q, want cancelled", runStatus)
	}
	var retries, starts, cancellations int
	if err := pool.QueryRow(ctx, "SELECT COUNT(*) FILTER (WHERE event_type='retry_scheduled'), COUNT(*) FILTER (WHERE event_type='started'), COUNT(*) FILTER (WHERE event_type='cancelled') FROM cip.experiment_validation_execution_events WHERE experiment_id=$1 AND evaluation_id=$2", experimentID, manifest.EvaluationID).Scan(&retries, &starts, &cancellations); err != nil {
		t.Fatal(err)
	}
	if retries != 1 || starts != 2 || cancellations != 1 {
		t.Fatalf("execution event counts retry/start/cancel=(%d,%d,%d), want (1,2,1)", retries, starts, cancellations)
	}
}
