package experiment

import (
	"context"
	"testing"
	"time"

	domainBacktest "github.com/Fatih918/crypto-tools/internal/backtest"
	domain "github.com/Fatih918/crypto-tools/internal/experiment"
	"github.com/Fatih918/crypto-tools/internal/jobs"
	"github.com/Fatih918/crypto-tools/internal/platform/database"
)

func TestValidationEvaluationSuccessFinalizationPostgresAcceptance(t *testing.T) {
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
	manifest, err := domain.BuildValidationEvaluationManifest(protocol, domain.ValidationRoleValidation, "validation")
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
		t.Fatalf("dispatch validation evaluation: %v", err)
	}
	queue, err := jobs.NewRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	lease, err := queue.Claim(ctx, jobs.ClaimOptions{WorkerID: "validation-success-worker", LeaseDuration: 30 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	if lease.ID != accepted.Job.ID {
		t.Fatalf("claimed job %s, want %s", lease.ID, accepted.Job.ID)
	}
	starter, err := NewValidationEvaluationStartService(pool)
	if err != nil {
		t.Fatal(err)
	}
	started, err := starter.Start(ctx, ValidationEvaluationStartRequest{
		ExperimentID: experimentID, EvaluationID: manifest.EvaluationID, JobID: lease.ID,
		WorkerID: "validation-success-worker", QueueAttempt: lease.Attempts, StartedAt: created.Add(4 * time.Minute),
	})
	if err != nil {
		t.Fatalf("start validation run: %v", err)
	}

	input := manifest.Input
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
		t.Fatalf("calculate deterministic empty-trade metrics: %v", err)
	}
	finalizer, err := NewValidationEvaluationFinalizationService(pool)
	if err != nil {
		t.Fatal(err)
	}
	if err := finalizer.FinalizeSuccess(ctx, ValidationEvaluationSuccessRequest{
		ExperimentID: experimentID, EvaluationID: manifest.EvaluationID, JobID: lease.ID,
		BacktestRunID: started.BacktestRunID, WorkerID: "validation-success-worker",
		QueueAttempt: lease.Attempts, FinishedAt: created.Add(5 * time.Minute),
		Simulation: simulation, Metrics: metrics,
	}); err != nil {
		t.Fatalf("atomically finalize successful validation evaluation: %v", err)
	}
	job, err := queue.Get(ctx, lease.ID)
	if err != nil {
		t.Fatal(err)
	}
	if job.Status != "succeeded" {
		t.Fatalf("queue status=%q, want succeeded", job.Status)
	}
	runs, err := database.NewBacktestRunRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	run, err := runs.Get(ctx, started.BacktestRunID)
	if err != nil {
		t.Fatal(err)
	}
	if run.Status != domainBacktest.BacktestRunSucceeded {
		t.Fatalf("M13 run status=%q, want succeeded", run.Status)
	}
	results, err := database.NewBacktestResultRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	summary, err := results.ReadSummary(ctx, started.BacktestRunID)
	if err != nil {
		t.Fatalf("read immutable validation result summary: %v", err)
	}
	if summary.ResultFingerprint == "" || summary.EquityPointCount != 2 {
		t.Fatalf("persisted result summary is incomplete: %+v", summary)
	}
	var successEvents int
	if err := pool.QueryRow(ctx, "SELECT COUNT(*) FROM cip.experiment_validation_execution_events WHERE experiment_id=$1 AND evaluation_id=$2 AND event_type='succeeded'", experimentID, manifest.EvaluationID).Scan(&successEvents); err != nil {
		t.Fatal(err)
	}
	if successEvents != 1 {
		t.Fatalf("success execution events=%d, want exactly one", successEvents)
	}
}
