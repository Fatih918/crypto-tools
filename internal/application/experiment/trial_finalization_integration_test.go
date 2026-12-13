package experiment

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	domainBacktest "github.com/Fatih918/crypto-tools/internal/backtest"
	domainExperiment "github.com/Fatih918/crypto-tools/internal/experiment"
	"github.com/Fatih918/crypto-tools/internal/jobs"
	"github.com/Fatih918/crypto-tools/internal/platform/database"
)

func TestTrialTerminalFailurePersistencePostgresIntegration(t *testing.T) {
	pool := openExperimentSubmissionDatabase(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	input := trialStartTestInput()
	experimentID := submissionUUID(t)
	input.Dataset.ID = "trial-start-dataset-" + experimentID
	input.Dataset.Fingerprint = domainBacktest.FingerprintDataset([]byte(experimentID))
	plan, err := domainExperiment.BuildPlan(trialStartTestDefinition(), input,
		[]domainExperiment.ParameterGridDimension{
			{Name: "window", Values: []json.RawMessage{json.RawMessage("3")}},
			{Name: "threshold", Values: []json.RawMessage{json.RawMessage("1.0")}},
		}, 100, domainExperiment.DefaultResourceLimits())
	if err != nil {
		t.Fatalf("build plan: %v", err)
	}
	submitter, err := NewSubmissionService(pool, jobs.DefaultMaxPendingJobs)
	if err != nil {
		t.Fatalf("create submitter: %v", err)
	}
	submission, err := submitter.Submit(ctx, SubmissionRequest{
		ExperimentID: experimentID, IdempotencyKey: "trial-terminal-" + experimentID,
		Plan: plan, CreatedAt: time.Now().UTC().Add(-time.Minute).Truncate(time.Microsecond),
		MaxAttempts: 1, Priority: 32767,
	})
	if err != nil {
		t.Fatalf("submit experiment: %v", err)
	}
	queue, err := jobs.NewRepository(pool)
	if err != nil {
		t.Fatalf("create queue repository: %v", err)
	}
	workerID := "trial-terminal-integration-worker"
	job, err := queue.Claim(ctx, jobs.ClaimOptions{WorkerID: workerID, LeaseDuration: 30 * time.Second})
	if err != nil {
		t.Fatalf("claim trial job: %v", err)
	}
	if job.ID != submission.TrialJobs[0].ID {
		t.Fatalf("claimed job %s, want %s", job.ID, submission.TrialJobs[0].ID)
	}
	startService, err := NewTrialStartService(pool)
	if err != nil {
		t.Fatalf("create start service: %v", err)
	}
	startedAt := time.Now().UTC().Truncate(time.Microsecond)
	start, err := startService.Start(ctx, TrialStartRequest{
		ExperimentID: experimentID, TrialID: plan.Trials[0].ID, Ordinal: 0,
		JobID: job.ID, WorkerID: workerID, StartedAt: startedAt,
	})
	if err != nil {
		t.Fatalf("start trial: %v", err)
	}

	experiments, err := database.NewExperimentRepository(pool)
	if err != nil {
		t.Fatalf("create experiment repository: %v", err)
	}
	runs, err := database.NewBacktestRunRepository(pool)
	if err != nil {
		t.Fatalf("create run repository: %v", err)
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin terminal transaction: %v", err)
	}
	defer tx.Rollback(ctx)
	if err := queue.AssertLeaseInTx(ctx, tx, job.ID, workerID); err != nil {
		t.Fatalf("assert active queue lease: %v", err)
	}
	if err := experiments.LockRunningTrialInTx(ctx, tx, experimentID, plan.Trials[0].ID, 0, start.Attempt, start.BacktestRunID); err != nil {
		t.Fatalf("lock expected running trial: %v", err)
	}
	finishedAt := startedAt.Add(time.Minute)
	if err := runs.AppendStatusInTx(ctx, tx, start.BacktestRunID, domainBacktest.BacktestRunFailed, finishedAt); err != nil {
		t.Fatalf("append failed M13 run status: %v", err)
	}
	if err := experiments.AppendTerminalEventInTx(ctx, tx, plan.Trials[0].ID, start.Attempt,
		start.BacktestRunID, "failed", finishedAt, "INTEGRATION_FAILURE", ""); err != nil {
		t.Fatalf("append failed trial event: %v", err)
	}
	next, err := queue.FailInTx(ctx, tx, job.ID, workerID, jobs.JobError{
		Code: "INTEGRATION_FAILURE", Message: "deterministic integration failure", Retryable: false,
	}, 0)
	if err != nil {
		t.Fatalf("finalize queue job failure: %v", err)
	}
	if next != "failed" {
		t.Fatalf("queue next status = %q, want failed", next)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatalf("commit terminal transaction: %v", err)
	}

	loaded, err := queue.Get(ctx, job.ID)
	if err != nil {
		t.Fatalf("read failed queue job: %v", err)
	}
	if loaded.Status != "failed" {
		t.Fatalf("queue status = %q, want failed", loaded.Status)
	}
	var trialStatus, runStatus string
	if err := pool.QueryRow(ctx, "SELECT event_type FROM cip.experiment_trial_events WHERE trial_id=$1 ORDER BY event_id DESC LIMIT 1", plan.Trials[0].ID).Scan(&trialStatus); err != nil {
		t.Fatalf("read trial terminal state: %v", err)
	}
	if err := pool.QueryRow(ctx, "SELECT status FROM cip.backtest_run_events WHERE run_id=$1 ORDER BY event_id DESC LIMIT 1", start.BacktestRunID).Scan(&runStatus); err != nil {
		t.Fatalf("read run terminal state: %v", err)
	}
	if trialStatus != "failed" || runStatus != string(domainBacktest.BacktestRunFailed) {
		t.Fatalf("terminal states trial=%q run=%q, want failed/failed", trialStatus, runStatus)
	}
}
