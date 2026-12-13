package experiment

import (
	"context"
	"encoding/json"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	appBacktest "github.com/Fatih918/crypto-tools/internal/application/backtest"
	domainBacktest "github.com/Fatih918/crypto-tools/internal/backtest"
	domainExperiment "github.com/Fatih918/crypto-tools/internal/experiment"
	"github.com/Fatih918/crypto-tools/internal/jobs"
	"github.com/Fatih918/crypto-tools/internal/marketdata"
	"github.com/Fatih918/crypto-tools/internal/platform/database"
	"github.com/Fatih918/crypto-tools/internal/workerprotocol"
	"github.com/Fatih918/crypto-tools/internal/workersupervisor"
	"github.com/jackc/pgx/v5/pgxpool"
)

type experimentAcceptanceExecutor struct {
	calls atomic.Int64
}

func (e *experimentAcceptanceExecutor) Identity() domainBacktest.StrategyIdentity {
	return domainBacktest.StrategyIdentity{ID: "cip.test.trial-start", Version: 1}
}

func (e *experimentAcceptanceExecutor) Execute(ctx context.Context, _ appBacktest.StrategyExecutionInput) ([]domainBacktest.PortfolioSignal, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	e.calls.Add(1)
	// An intentionally empty signal set exercises the real M13 portfolio and
	// metrics pipeline without asserting any trading edge or profitability.
	return []domainBacktest.PortfolioSignal{}, nil
}

type experimentAcceptanceUnusedExecutor struct{}

func (experimentAcceptanceUnusedExecutor) Execute(context.Context, workerprotocol.JobEnvelope) (workerprotocol.JobResult, error) {
	return workerprotocol.JobResult{}, fmt.Errorf("experiment jobs must never reach the generic executor")
}

func TestExperimentPostgresWorkerAcceptanceExecutesEveryDistinctTrial(t *testing.T) {
	pool := openExperimentSubmissionDatabase(t)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	experimentID := submissionUUID(t)
	providerID, scope, evaluationRange, candles := insertExperimentAcceptanceFixture(t, ctx, pool)
	snapshot, err := appBacktest.BuildDatasetSnapshot(providerID, []domainBacktest.InstrumentScope{scope}, evaluationRange, candles)
	if err != nil {
		t.Fatalf("build immutable dataset snapshot: %v", err)
	}

	input := trialStartTestInput()
	input.Dataset.ID = "m14-experiment-acceptance-" + experimentID
	input.Dataset.ProviderID = providerID
	input.Dataset.Fingerprint = snapshot.Fingerprint
	input.Scopes = []domainBacktest.InstrumentScope{scope}
	input.Range = evaluationRange

	plan, err := domainExperiment.BuildPlan(trialStartTestDefinition(), input, []domainExperiment.ParameterGridDimension{
		{Name: "window", Values: []json.RawMessage{json.RawMessage("3"), json.RawMessage("4")}},
		{Name: "threshold", Values: []json.RawMessage{json.RawMessage("1.0"), json.RawMessage("2.0")}},
	}, int64(len(candles)), domainExperiment.DefaultResourceLimits())
	if err != nil {
		t.Fatalf("build bounded multi-trial plan: %v", err)
	}
	if plan.TrialCount != 4 {
		t.Fatalf("plan contains %d trials, want four distinct parameter combinations", plan.TrialCount)
	}

	submitter, err := NewSubmissionService(pool, jobs.DefaultMaxPendingJobs)
	if err != nil {
		t.Fatalf("create experiment submission service: %v", err)
	}
	submission, err := submitter.Submit(ctx, SubmissionRequest{
		ExperimentID: experimentID, IdempotencyKey: "m14-4-5-" + experimentID,
		Plan: plan, CreatedAt: time.Now().UTC().Add(-time.Minute).Truncate(time.Microsecond),
		MaxAttempts: 2, Priority: 32767,
	})
	if err != nil {
		t.Fatalf("submit experiment: %v", err)
	}
	if !submission.Created || len(submission.TrialJobs) != plan.TrialCount {
		t.Fatalf("submission = created:%t jobs:%d, want created and %d jobs", submission.Created, len(submission.TrialJobs), plan.TrialCount)
	}

	jobRepository, err := jobs.NewRepository(pool)
	if err != nil {
		t.Fatalf("create durable job repository: %v", err)
	}
	runRepository, err := database.NewBacktestRunRepository(pool)
	if err != nil {
		t.Fatalf("create M13 run repository: %v", err)
	}
	datasetResolver, err := appBacktest.NewPostgresDatasetResolverWithConfig(pool, appBacktest.PostgresDatasetResolverConfig{MaxCandles: 50000})
	if err != nil {
		t.Fatalf("create PostgreSQL dataset resolver: %v", err)
	}
	strategies := appBacktest.NewStrategyExecutorRegistry()
	synthetic := &experimentAcceptanceExecutor{}
	if err := strategies.Register(synthetic); err != nil {
		t.Fatalf("register test-only strategy executor: %v", err)
	}
	pipeline, err := appBacktest.NewExecutionPipeline(runRepository, datasetResolver, strategies)
	if err != nil {
		t.Fatalf("create real M13 execution pipeline: %v", err)
	}
	startService, err := NewTrialStartService(pool)
	if err != nil {
		t.Fatalf("create trial start service: %v", err)
	}
	finalizationService, err := NewTrialFinalizationService(pool)
	if err != nil {
		t.Fatalf("create atomic trial finalization service: %v", err)
	}
	handler, err := NewManagedHandler(pipeline, startService, finalizationService, finalizationService)
	if err != nil {
		t.Fatalf("create experiment managed handler: %v", err)
	}
	supervisor, err := workersupervisor.New(jobRepository, experimentAcceptanceUnusedExecutor{}, workersupervisor.Config{
		WorkerID: "m14-4-5-postgres-acceptance", LeaseDuration: 6 * time.Second,
		HeartbeatInterval: time.Second, PollInterval: 10 * time.Millisecond, RetryDelay: 20 * time.Millisecond,
		ManagedHandlers: map[string]workersupervisor.ManagedJobHandler{TrialExecuteJobType: handler},
	})
	if err != nil {
		t.Fatalf("create real worker supervisor: %v", err)
	}

	workerCtx, stopWorker := context.WithCancel(ctx)
	workerDone := make(chan error, 1)
	go func() { workerDone <- supervisor.Run(workerCtx) }()

	terminalJobs := make(map[string]jobs.Job, len(submission.TrialJobs))
	deadline := time.Now().Add(45 * time.Second)
	for time.Now().Before(deadline) && len(terminalJobs) != len(submission.TrialJobs) {
		for _, submitted := range submission.TrialJobs {
			if _, done := terminalJobs[submitted.ID]; done {
				continue
			}
			current, getErr := jobRepository.Get(ctx, submitted.ID)
			if getErr == nil && (current.Status == "succeeded" || current.Status == "failed" || current.Status == "cancelled") {
				terminalJobs[submitted.ID] = current
			}
		}
		if len(terminalJobs) == len(submission.TrialJobs) {
			break
		}
		select {
		case workerErr := <-workerDone:
			stopWorker()
			t.Fatalf("worker stopped before all experiment trials finalized: %v", workerErr)
		case <-time.After(25 * time.Millisecond):
		case <-ctx.Done():
			stopWorker()
			t.Fatalf("timed out waiting for experiment trials: %v", ctx.Err())
		}
	}
	stopWorker()
	select {
	case workerErr := <-workerDone:
		if workerErr != nil {
			t.Fatalf("worker shutdown: %v", workerErr)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("worker did not stop after cancellation")
	}
	if len(terminalJobs) != len(submission.TrialJobs) {
		t.Fatalf("only %d of %d trial jobs reached terminal state", len(terminalJobs), len(submission.TrialJobs))
	}
	for _, job := range terminalJobs {
		if job.Status != "succeeded" || job.Attempts != 1 {
			t.Fatalf("trial queue job did not succeed on first attempt: %+v", job)
		}
	}
	if got := synthetic.calls.Load(); got != int64(plan.TrialCount) {
		t.Fatalf("synthetic executor called %d times, want %d", got, plan.TrialCount)
	}

	var succeededTrials, runningEvents, succeededEvents int
	if err := pool.QueryRow(ctx, `
		SELECT COUNT(*) FILTER (WHERE latest.event_type='succeeded'),
		       COUNT(*) FILTER (WHERE events.running_count=1),
		       COUNT(*) FILTER (WHERE events.succeeded_count=1)
		FROM cip.experiment_trials trial
		JOIN LATERAL (
			SELECT event_type FROM cip.experiment_trial_events
			WHERE trial_id=trial.trial_id ORDER BY event_id DESC LIMIT 1
		) latest ON TRUE
		JOIN LATERAL (
			SELECT COUNT(*) FILTER (WHERE event_type='running') AS running_count,
			       COUNT(*) FILTER (WHERE event_type='succeeded') AS succeeded_count
			FROM cip.experiment_trial_events WHERE trial_id=trial.trial_id
		) events ON TRUE
		WHERE trial.experiment_id=$1
	`, experimentID).Scan(&succeededTrials, &runningEvents, &succeededEvents); err != nil {
		t.Fatalf("verify persisted trial lifecycle events: %v", err)
	}
	if succeededTrials != plan.TrialCount || runningEvents != plan.TrialCount || succeededEvents != plan.TrialCount {
		t.Fatalf("persisted trial lifecycle counts succeeded=%d running=%d success_events=%d; want %d each",
			succeededTrials, runningEvents, succeededEvents, plan.TrialCount)
	}

	for _, trial := range plan.Trials {
		runID, resultFingerprint, err := acceptanceTrialResult(ctx, pool, trial.ID)
		if err != nil {
			t.Fatalf("read persisted result for trial %s: %v", trial.ID, err)
		}
		if runID == "" || len(resultFingerprint) != 64 {
			t.Fatalf("trial %s missing M13 run/result binding: run=%q fingerprint=%q", trial.ID, runID, resultFingerprint)
		}
		manifest, err := runRepository.Get(ctx, runID)
		if err != nil {
			t.Fatalf("read persisted M13 run %s: %v", runID, err)
		}
		if manifest.Status != domainBacktest.BacktestRunSucceeded ||
			manifest.Input.Dataset.Fingerprint != snapshot.Fingerprint {
			t.Fatalf("M13 run %s lost successful state or dataset fingerprint: %+v", runID, manifest)
		}
	}
}

func acceptanceTrialResult(ctx context.Context, pool *pgxpool.Pool, trialID string) (string, string, error) {
	var runID, fingerprint string
	err := pool.QueryRow(ctx, `
		SELECT backtest_run_id, result_fingerprint
		FROM cip.experiment_trial_events
		WHERE trial_id=$1 AND event_type='succeeded'
		ORDER BY event_id DESC LIMIT 1
	`, trialID).Scan(&runID, &fingerprint)
	return runID, fingerprint, err
}

func insertExperimentAcceptanceFixture(
	t *testing.T,
	ctx context.Context,
	pool *pgxpool.Pool,
) (string, domainBacktest.InstrumentScope, domainBacktest.EvaluationRange, []marketdata.Candle) {
	t.Helper()
	providerID := "m14-experiment-acceptance-" + submissionUUID(t)
	venueID, baseAssetID, quoteAssetID, instrumentID := submissionUUID(t), submissionUUID(t), submissionUUID(t), submissionUUID(t)
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin experiment acceptance fixture: %v", err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()

	fixtures := []struct {
		query string
		args  []any
	}{
		{"INSERT INTO cip.assets (id, asset_kind, name, symbol) VALUES ($1, 'other', $2, $3)", []any{baseAssetID, "M14 Acceptance Base", "M14B" + baseAssetID[:8]}},
		{"INSERT INTO cip.assets (id, asset_kind, name, symbol) VALUES ($1, 'other', $2, $3)", []any{quoteAssetID, "M14 Acceptance Quote", "M14Q" + quoteAssetID[:8]}},
		{"INSERT INTO cip.venues (id, venue_code, name) VALUES ($1, $2, $3)", []any{venueID, providerID, "M14 Experiment Acceptance Venue"}},
		{"INSERT INTO cip.instruments (id, venue_id, base_asset_id, quote_asset_id, market_type, venue_symbol, status) VALUES ($1, $2, $3, $4, 'spot', $5, 'active')", []any{instrumentID, venueID, baseAssetID, quoteAssetID, "M14-ACCEPTANCE-" + instrumentID[:8]}},
	}
	for _, fixture := range fixtures {
		if _, err := tx.Exec(ctx, fixture.query, fixture.args...); err != nil {
			t.Fatalf("insert experiment identity fixture: %v", err)
		}
	}

	start := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	evaluationRange := domainBacktest.EvaluationRange{Start: start, End: start.Add(24 * time.Hour)}
	candles := make([]marketdata.Candle, 24)
	for i := range candles {
		openTime := start.Add(time.Duration(i) * time.Hour)
		candle := marketdata.Candle{
			ID: submissionUUID(t), InstrumentID: instrumentID, ProviderID: providerID,
			Timeframe: "1h", IntervalSeconds: 3600,
			OpenTime: openTime, CloseTime: openTime.Add(time.Hour - time.Millisecond),
			Open: "100", High: "101", Low: "99", Close: "100", Volume: "10",
			IsFinal: true, QualityStatus: "valid",
		}
		candles[i] = candle
		if _, err := tx.Exec(ctx, `
			INSERT INTO cip.market_candles (
				id, instrument_id, provider_id, timeframe, interval_seconds,
				open_time, close_time, open, high, low, close, volume,
				is_final, quality_status
			) VALUES (
				$1, $2, $3, $4, $5, $6, $7,
				$8::numeric, $9::numeric, $10::numeric, $11::numeric, $12::numeric,
				$13, $14
			)
		`, candle.ID, candle.InstrumentID, candle.ProviderID, candle.Timeframe,
			candle.IntervalSeconds, candle.OpenTime, candle.CloseTime, candle.Open,
			candle.High, candle.Low, candle.Close, candle.Volume, candle.IsFinal,
			candle.QualityStatus); err != nil {
			t.Fatalf("insert experiment acceptance candle %d: %v", i, err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatalf("commit experiment acceptance fixture: %v", err)
	}
	scope := domainBacktest.InstrumentScope{
		InstrumentID: instrumentID, VenueID: venueID, MarketType: "spot", Timeframe: "1h",
	}
	return providerID, scope, evaluationRange, candles
}
