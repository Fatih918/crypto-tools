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
	"github.com/Fatih918/crypto-tools/internal/strategy"
)

func TestTrialStartPostgresIntegrationIsAtomicAndIdempotent(t *testing.T) {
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
		t.Fatalf("build trial-start plan: %v", err)
	}

	submitter, err := NewSubmissionService(pool, jobs.DefaultMaxPendingJobs)
	if err != nil {
		t.Fatalf("create experiment submitter: %v", err)
	}
	submission, err := submitter.Submit(ctx, SubmissionRequest{
		ExperimentID:   experimentID,
		IdempotencyKey: "trial-start-" + experimentID,
		Plan:           plan,
		CreatedAt:      time.Now().UTC().Add(-time.Minute).Truncate(time.Microsecond),
		MaxAttempts:    3,
		Priority:       32767,
	})
	if err != nil {
		t.Fatalf("submit experiment: %v", err)
	}
	if len(submission.TrialJobs) != 1 {
		t.Fatalf("submitted %d trial jobs, want 1", len(submission.TrialJobs))
	}

	// Diagnose durable queue visibility before Claim. The claim query uses the
	// PostgreSQL clock, so compare the persisted availability against NOW()
	// rather than assuming the application and database clocks are aligned.
	var persistedStatus string
	var availableAt, databaseNow time.Time
	if err := pool.QueryRow(ctx, `
		SELECT status, available_at, NOW()
		FROM cip.compute_jobs
		WHERE id=$1
	`, submission.TrialJobs[0].ID).Scan(&persistedStatus, &availableAt, &databaseNow); err != nil {
		t.Fatalf("read submitted trial job before claim (job_id=%s): %v", submission.TrialJobs[0].ID, err)
	}
	if persistedStatus != "queued" || availableAt.After(databaseNow) {
		t.Fatalf("submitted trial job is not claimable: job_id=%s status=%q available_at=%s database_now=%s",
			submission.TrialJobs[0].ID, persistedStatus, availableAt.UTC().Format(time.RFC3339Nano),
			databaseNow.UTC().Format(time.RFC3339Nano))
	}

	queue, err := jobs.NewRepository(pool)
	if err != nil {
		t.Fatalf("create queue repository: %v", err)
	}
	workerID := "trial-start-integration-worker"
	claimed, err := queue.Claim(ctx, jobs.ClaimOptions{WorkerID: workerID, LeaseDuration: 30 * time.Second})
	if err != nil {
		t.Fatalf("claim experiment trial job: %v", err)
	}
	if claimed.ID != submission.TrialJobs[0].ID {
		t.Fatalf("claimed job %s, want %s", claimed.ID, submission.TrialJobs[0].ID)
	}

	service, err := NewTrialStartService(pool)
	if err != nil {
		t.Fatalf("create trial-start service: %v", err)
	}
	startedAt := time.Now().UTC().Truncate(time.Microsecond)
	request := TrialStartRequest{
		ExperimentID: experimentID,
		TrialID:      plan.Trials[0].ID,
		Ordinal:      0,
		JobID:        claimed.ID,
		WorkerID:     workerID,
		StartedAt:    startedAt,
	}
	first, err := service.Start(ctx, request)
	if err != nil {
		t.Fatalf("start experiment trial: %v", err)
	}
	if first.Attempt != 1 || first.BacktestRunID == "" || first.ReusedExistingRun {
		t.Fatalf("first trial start = %+v", first)
	}

	request.StartedAt = startedAt.Add(time.Second)
	retry, err := service.Start(ctx, request)
	if err != nil {
		t.Fatalf("retry trial start: %v", err)
	}
	if retry.BacktestRunID != first.BacktestRunID || retry.Attempt != first.Attempt || !retry.ReusedExistingRun {
		t.Fatalf("retry did not reuse original M13 run: first=%+v retry=%+v", first, retry)
	}

	runRepository, err := database.NewBacktestRunRepository(pool)
	if err != nil {
		t.Fatalf("create M13 run repository: %v", err)
	}
	manifest, err := runRepository.Get(ctx, first.BacktestRunID)
	if err != nil {
		t.Fatalf("read bound M13 run: %v", err)
	}
	if manifest.Status != domainBacktest.BacktestRunRunning || manifest.InputFingerprint != first.InputFingerprint {
		t.Fatalf("M13 run state/fingerprint mismatch: %+v", manifest)
	}

	var runningEvents, boundRunEvents int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM cip.experiment_trial_events
		WHERE trial_id=$1 AND event_type='running'`, plan.Trials[0].ID).Scan(&runningEvents); err != nil {
		t.Fatalf("count trial running events: %v", err)
	}
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM cip.experiment_trial_events
		WHERE trial_id=$1 AND event_type='running' AND backtest_run_id=$2`,
		plan.Trials[0].ID, first.BacktestRunID).Scan(&boundRunEvents); err != nil {
		t.Fatalf("count trial events bound to M13 run: %v", err)
	}
	if runningEvents != 1 || boundRunEvents != 1 {
		t.Fatalf("trial start events = %d, bound run events = %d; want exactly one each", runningEvents, boundRunEvents)
	}
}

func trialStartTestDefinition() strategy.Definition {
	minimum, maximum := 1.0, 10.0
	return strategy.Definition{
		Identity:    domainBacktest.StrategyIdentity{ID: "cip.test.trial-start", Version: 1},
		Name:        "Trial Start Test Strategy",
		Hypothesis:  "A deterministic integration-test strategy.",
		MarketTypes: []string{"spot"},
		Directions:  []string{"long"},
		Timeframes:  []string{"1h"},
		Parameters: []strategy.ParameterDefinition{
			{Name: "window", Type: strategy.ParameterInteger, Required: true, Minimum: &minimum, Maximum: &maximum},
			{Name: "threshold", Type: strategy.ParameterNumber, Required: true},
		},
		RequiredData:          []strategy.DataRequirement{{ID: "ohlcv", Description: "Finalized OHLCV", Finality: "finalized", Quality: "trusted"}},
		SignalAvailability:    "After confirmation.",
		EntrySemantics:        "Next open.",
		StopSemantics:         "Structural.",
		InvalidationSemantics: "Structure invalidation.",
		ExitSemantics:         "Fixed risk multiple.",
		UnsupportedBehavior:   "Reject unsupported inputs.",
		ImplementationID:      "cip.test.trial-start.v1",
	}
}

func trialStartTestInput() domainBacktest.BacktestReproducibilityInput {
	return domainBacktest.BacktestReproducibilityInput{
		Strategy: domainBacktest.StrategyConfiguration{
			Identity:         domainBacktest.StrategyIdentity{ID: "cip.test.trial-start", Version: 1},
			ImplementationID: "cip.test.trial-start.v1",
			Parameters:       json.RawMessage("{}"),
		},
		Dataset: domainBacktest.DatasetIdentity{
			ID:          "trial-start-dataset",
			ProviderID:  "binance",
			Fingerprint: domainBacktest.FingerprintDataset([]byte("trial-start-fixed-dataset")),
		},
		Scopes: []domainBacktest.InstrumentScope{{
			InstrumentID: "BTCUSDT", VenueID: "binance", MarketType: "spot", Timeframe: "1h",
		}},
		Range: domainBacktest.EvaluationRange{
			Start: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
			End:   time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC),
		},
		UniversePolicy: "fixed-universe-v1",
		Execution:      domainBacktest.DefaultExecutionPolicy(),
		Portfolio: domainBacktest.PortfolioConfig{
			QuoteCurrency: "USDT", InitialCash: "10000", AllowShort: false, MaxOpenPositions: 1,
			Sizing: domainBacktest.PositionSizingPolicy{
				Method: "fixed_risk", RiskBudgetBPS: 100, MaxNotionalBPS: 10000,
				QuantityStep: "0.000001", MinimumQuantity: "0.000001",
			},
		},
		TradingCosts:  domainBacktest.DefaultTradingCostPolicy(),
		CarryCosts:    domainBacktest.DefaultCarryCostPolicy(),
		EngineVersion: domainBacktest.BacktestEngineVersionV1,
		Performance:   domainBacktest.DefaultPerformancePolicy(),
	}
}
