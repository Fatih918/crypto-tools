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

func TestTrialSuccessFinalizationPostgresIntegrationIsAtomic(t *testing.T) {
	pool := openExperimentSubmissionDatabase(t)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	input := trialStartTestInput()
	experimentID := submissionUUID(t)
	input.Dataset.ID = "trial-success-dataset-" + experimentID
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
		ExperimentID: experimentID, IdempotencyKey: "trial-success-" + experimentID,
		Plan: plan, CreatedAt: time.Now().UTC().Truncate(time.Microsecond),
		MaxAttempts: 1, Priority: 32767,
	})
	if err != nil {
		t.Fatalf("submit experiment: %v", err)
	}

	queue, err := jobs.NewRepository(pool)
	if err != nil {
		t.Fatalf("create queue repository: %v", err)
	}
	workerID := "trial-success-integration-worker"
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

	simulation := domainBacktest.PortfolioSimulationResult{
		RunID:        start.BacktestRunID,
		TradingCosts: domainBacktest.DefaultTradingCostPolicy(),
		CarryCosts:   domainBacktest.DefaultCarryCostPolicy(),
		Trades:       []domainBacktest.TradeRecord{},
		CarryRecords: []domainBacktest.PortfolioCarryRecord{},
		Rejections:   []domainBacktest.PortfolioOrderRejection{},
		Equity: []domainBacktest.PortfolioEquityPoint{
			{At: input.Range.End.Add(-time.Hour), Cash: "10000", Equity: "10000", OpenPositions: 0},
			{At: input.Range.End, Cash: "10000", Equity: "10000", OpenPositions: 0},
		},
	}
	metrics, err := domainBacktest.CalculatePerformanceMetrics(domainBacktest.PerformanceMetricsRequest{
		Policy:          domainBacktest.DefaultPerformancePolicy(),
		InitialEquity:   input.Portfolio.InitialCash,
		EvaluationStart: input.Range.Start,
		EvaluationEnd:   input.Range.End,
		Simulation:      simulation,
	})
	if err != nil {
		t.Fatalf("calculate metrics: %v", err)
	}

	finalizer, err := NewTrialFinalizationService(pool)
	if err != nil {
		t.Fatalf("create trial finalizer: %v", err)
	}
	finishedAt := startedAt.Add(time.Minute)
	if err := finalizer.FinalizeSuccess(ctx, TrialSuccessFinalizationRequest{
		ExperimentID: experimentID, TrialID: plan.Trials[0].ID, Ordinal: 0,
		Attempt: start.Attempt, BacktestRunID: start.BacktestRunID,
		JobID: job.ID, WorkerID: workerID, FinishedAt: finishedAt,
		Simulation: simulation, Metrics: metrics,
	}); err != nil {
		t.Fatalf("finalize successful trial: %v", err)
	}

	completedJob, err := queue.Get(ctx, job.ID)
	if err != nil {
		t.Fatalf("read completed queue job: %v", err)
	}
	if completedJob.Status != "succeeded" {
		t.Fatalf("queue status = %q, want succeeded", completedJob.Status)
	}
	runs, err := database.NewBacktestRunRepository(pool)
	if err != nil {
		t.Fatalf("create run repository: %v", err)
	}
	manifest, err := runs.Get(ctx, start.BacktestRunID)
	if err != nil {
		t.Fatalf("read completed M13 run: %v", err)
	}
	if manifest.Status != domainBacktest.BacktestRunSucceeded {
		t.Fatalf("M13 run status = %q, want succeeded", manifest.Status)
	}
	results, err := database.NewBacktestResultRepository(pool)
	if err != nil {
		t.Fatalf("create result repository: %v", err)
	}
	_, _, err = results.Get(ctx, start.BacktestRunID)
	if err != nil {
		t.Fatalf("read persisted M13 result: %v", err)
	}

	var eventType, resultFingerprint string
	if err := pool.QueryRow(ctx, "SELECT event_type, result_fingerprint FROM cip.experiment_trial_events WHERE trial_id=$1 ORDER BY event_id DESC LIMIT 1",
		plan.Trials[0].ID).Scan(&eventType, &resultFingerprint); err != nil {
		t.Fatalf("read terminal trial event: %v", err)
	}
	if eventType != "succeeded" || len(resultFingerprint) != 64 {
		t.Fatalf("terminal trial event type=%q fingerprint=%q; want succeeded and SHA-256", eventType, resultFingerprint)
	}
	var resultCount int
	if err := pool.QueryRow(ctx, "SELECT COUNT(*) FROM cip.backtest_run_results WHERE run_id=$1", start.BacktestRunID).Scan(&resultCount); err != nil {
		t.Fatalf("count persisted result envelope: %v", err)
	}
	if resultCount != 1 {
		t.Fatalf("persisted result envelopes = %d, want 1", resultCount)
	}
}
