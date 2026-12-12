package database

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/Fatih918/crypto-tools/internal/backtest"
)

func TestBacktestRunRepositoryPostgresIntegration(t *testing.T) {
	databaseURL := os.Getenv("CIP_TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("CIP_TEST_DATABASE_URL is not set")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	pool, err := Open(ctx, PoolConfig{
		URL: databaseURL, MaxConns: 3, MinConns: 0, HealthTimeout: 5 * time.Second,
	})
	if err != nil {
		t.Fatalf("open integration database: %v", err)
	}
	defer pool.Close()
	if err := ApplyMigrations(ctx, pool); err != nil {
		t.Fatalf("apply migrations: %v", err)
	}
	for _, table := range []string{
		"cip.backtest_run_results", "cip.backtest_trade_records",
		"cip.backtest_equity_points", "cip.backtest_carry_records",
		"cip.backtest_order_rejections", "cip.backtest_performance_metrics",
	} {
		var relation string
		if err := pool.QueryRow(ctx, "SELECT to_regclass($1)::text", table).Scan(&relation); err != nil {
			t.Fatalf("check result table %s: %v", table, err)
		}
		if relation == "" {
			t.Fatalf("result table %s was not created by migrations", table)
		}
	}

	outer, err := pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin fixture transaction: %v", err)
	}
	defer outer.Rollback(ctx)

	repository, err := NewBacktestRunRepository(outer)
	if err != nil {
		t.Fatalf("create repository: %v", err)
	}
	manifest := integrationBacktestRunManifest(t)
	if err := repository.Create(ctx, manifest); err != nil {
		t.Fatalf("create run: %v", err)
	}
	if err := repository.Create(ctx, manifest); !errors.Is(err, ErrBacktestRunConflict) {
		t.Fatalf("duplicate create error = %v, want ErrBacktestRunConflict", err)
	}

	queued, err := repository.Get(ctx, manifest.RunID)
	if err != nil {
		t.Fatalf("get queued run: %v", err)
	}
	if queued.Status != backtest.BacktestRunQueued || queued.StartedAt != nil || queued.FinishedAt != nil {
		t.Fatalf("unexpected queued run: %+v", queued)
	}

	started := manifest.CreatedAt.Add(time.Minute)
	if err := repository.AppendStatus(ctx, manifest.RunID, backtest.BacktestRunRunning, started); err != nil {
		t.Fatalf("append running status: %v", err)
	}
	if err := repository.AppendStatus(ctx, manifest.RunID, backtest.BacktestRunSucceeded, started.Add(time.Hour)); err != nil {
		t.Fatalf("append succeeded status: %v", err)
	}
	if err := repository.AppendStatus(ctx, manifest.RunID, backtest.BacktestRunFailed, started.Add(2*time.Hour)); !errors.Is(err, ErrInvalidBacktestRun) {
		t.Fatalf("terminal transition error = %v, want ErrInvalidBacktestRun", err)
	}

	loaded, err := repository.Get(ctx, manifest.RunID)
	if err != nil {
		t.Fatalf("get terminal run: %v", err)
	}
	if loaded.Status != backtest.BacktestRunSucceeded ||
		loaded.StartedAt == nil || !loaded.StartedAt.Equal(started) ||
		loaded.FinishedAt == nil || !loaded.FinishedAt.Equal(started.Add(time.Hour)) ||
		loaded.InputFingerprint != manifest.InputFingerprint {
		t.Fatalf("unexpected reconstructed run: %+v", loaded)
	}

	resultRepository, err := NewBacktestResultRepository(outer)
	if err != nil {
		t.Fatalf("create result repository: %v", err)
	}
	simulation := backtest.PortfolioSimulationResult{
		RunID: manifest.RunID, TradingCosts: backtest.DefaultTradingCostPolicy(),
		CarryCosts: backtest.DefaultCarryCostPolicy(),
		Trades:     []backtest.TradeRecord{}, CarryRecords: []backtest.PortfolioCarryRecord{},
		Rejections: []backtest.PortfolioOrderRejection{},
		Equity: []backtest.PortfolioEquityPoint{
			{At: manifest.Input.Range.End.Add(-time.Hour), Cash: "10000", Equity: "10000", OpenPositions: 0},
			{At: manifest.Input.Range.End, Cash: "10000", Equity: "10000", OpenPositions: 0},
		},
	}
	metrics, err := backtest.CalculatePerformanceMetrics(backtest.PerformanceMetricsRequest{
		Policy: backtest.DefaultPerformancePolicy(), InitialEquity: "10000",
		EvaluationStart: manifest.Input.Range.Start, EvaluationEnd: manifest.Input.Range.End,
		Simulation: simulation,
	})
	if err != nil {
		t.Fatalf("calculate integration metrics: %v", err)
	}
	if err := resultRepository.Store(ctx, simulation, metrics); err != nil {
		t.Fatalf("store result: %v", err)
	}
	if err := resultRepository.Store(ctx, simulation, metrics); !errors.Is(err, ErrBacktestResultConflict) {
		t.Fatalf("duplicate result error = %v, want ErrBacktestResultConflict", err)
	}
	storedSimulation, storedMetrics, err := resultRepository.Get(ctx, manifest.RunID)
	if err != nil {
		t.Fatalf("get stored result: %v", err)
	}
	if storedSimulation.RunID != simulation.RunID || len(storedSimulation.Equity) != 2 ||
		storedSimulation.Equity[0].Equity != "10000" ||
		storedMetrics.TotalReturnPercent != metrics.TotalReturnPercent {
		t.Fatalf("unexpected stored result: simulation=%+v metrics=%+v", storedSimulation, storedMetrics)
	}

	summary, err := resultRepository.ReadSummary(ctx, manifest.RunID)
	if err != nil {
		t.Fatalf("read result summary: %v", err)
	}
	if summary.TradeCount != 0 || summary.EquityPointCount != 2 || summary.CarryRecordCount != 0 || summary.RejectionCount != 0 {
		t.Fatalf("unexpected result summary counts: %+v", summary)
	}
	firstPage, err := resultRepository.ReadPage(ctx, manifest.RunID, "equity", "", 1)
	if err != nil {
		t.Fatalf("read first equity page: %v", err)
	}
	if len(firstPage.Items) != 1 || firstPage.NextCursor == "" {
		t.Fatalf("unexpected first equity page: %+v", firstPage)
	}
	secondPage, err := resultRepository.ReadPage(ctx, manifest.RunID, "equity", firstPage.NextCursor, 1)
	if err != nil {
		t.Fatalf("read second equity page: %v", err)
	}
	if len(secondPage.Items) != 1 || secondPage.NextCursor != "" {
		t.Fatalf("unexpected second equity page: %+v", secondPage)
	}
	if _, err := resultRepository.ReadPage(ctx, "missing-result", "equity", "", 1); !errors.Is(err, ErrBacktestResultNotFound) {
		t.Fatalf("missing paged result error = %v, want ErrBacktestResultNotFound", err)
	}
	if _, _, err := resultRepository.Get(ctx, "missing-result"); !errors.Is(err, ErrBacktestResultNotFound) {
		t.Fatalf("missing result error = %v, want ErrBacktestResultNotFound", err)
	}

	// PostgreSQL marks the current transaction as aborted after a statement-level
	// trigger error. Savepoints isolate these expected append-only violations so
	// later repository assertions can continue in the fixture transaction.
	assertAppendOnlyViolation := func(name, query string, args ...any) {
		t.Helper()
		if _, err := outer.Exec(ctx, "SAVEPOINT "+name); err != nil {
			t.Fatalf("create savepoint %s: %v", name, err)
		}
		if _, err := outer.Exec(ctx, query, args...); err == nil {
			t.Errorf("append-only operation %q was not rejected", name)
		}
		if _, err := outer.Exec(ctx, "ROLLBACK TO SAVEPOINT "+name); err != nil {
			t.Fatalf("rollback savepoint %s: %v", name, err)
		}
		if _, err := outer.Exec(ctx, "RELEASE SAVEPOINT "+name); err != nil {
			t.Fatalf("release savepoint %s: %v", name, err)
		}
	}
	assertAppendOnlyViolation(
		"result_envelope_update",
		"UPDATE cip.backtest_run_results SET result_fingerprint = result_fingerprint WHERE run_id = $1",
		manifest.RunID,
	)

	if _, err := repository.Get(ctx, "missing-run"); !errors.Is(err, ErrBacktestRunNotFound) {
		t.Fatalf("missing run error = %v, want ErrBacktestRunNotFound", err)
	}

	assertAppendOnlyViolation(
		"run_manifest_update",
		"UPDATE cip.backtest_runs SET manifest = manifest WHERE run_id = $1",
		manifest.RunID,
	)
	assertAppendOnlyViolation(
		"run_event_delete",
		"DELETE FROM cip.backtest_run_events WHERE run_id = $1",
		manifest.RunID,
	)
}

func TestValidateBacktestRunTransition(t *testing.T) {
	created := time.Date(2026, 12, 9, 0, 0, 0, 0, time.UTC)
	started := created.Add(time.Minute)
	tests := []struct {
		name      string
		current   backtest.BacktestRunStatus
		next      backtest.BacktestRunStatus
		at        time.Time
		wantError bool
	}{
		{name: "queued to running", current: backtest.BacktestRunQueued, next: backtest.BacktestRunRunning, at: started},
		{name: "queued to cancelled", current: backtest.BacktestRunQueued, next: backtest.BacktestRunCancelled, at: started},
		{name: "queued to succeeded", current: backtest.BacktestRunQueued, next: backtest.BacktestRunSucceeded, at: started, wantError: true},
		{name: "running to succeeded", current: backtest.BacktestRunRunning, next: backtest.BacktestRunSucceeded, at: started},
		{name: "running to running", current: backtest.BacktestRunRunning, next: backtest.BacktestRunRunning, at: started, wantError: true},
		{name: "terminal transition", current: backtest.BacktestRunSucceeded, next: backtest.BacktestRunFailed, at: started, wantError: true},
		{name: "non UTC", current: backtest.BacktestRunQueued, next: backtest.BacktestRunRunning, at: started.In(time.FixedZone("UTC+7", 7*60*60)), wantError: true},
		{name: "before creation", current: backtest.BacktestRunQueued, next: backtest.BacktestRunRunning, at: created.Add(-time.Second), wantError: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			err := validateBacktestRunTransition(test.current, test.next, test.at, created, created)
			if (err != nil) != test.wantError {
				t.Fatalf("transition error = %v, wantError %v", err, test.wantError)
			}
		})
	}
}

func integrationBacktestRunManifest(t *testing.T) backtest.BacktestRunManifest {
	t.Helper()
	input := backtest.BacktestReproducibilityInput{
		Strategy: backtest.StrategyConfiguration{
			Identity:   backtest.StrategyIdentity{ID: "integration-strategy", Version: 1},
			Parameters: []byte("{\"lookback\":14}"),
		},
		Dataset: backtest.DatasetIdentity{
			ID: "integration-dataset", Fingerprint: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
			ProviderID: "binance_spot",
		},
		Scopes: []backtest.InstrumentScope{{
			InstrumentID: "integration-instrument", VenueID: "binance_spot",
			MarketType: "spot", Timeframe: "1h",
		}},
		Range: backtest.EvaluationRange{
			Start: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC),
			End:   time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC),
		},
		UniversePolicy: "fixed-universe-v1",
		Execution:      backtest.DefaultExecutionPolicy(),
		Portfolio: backtest.PortfolioConfig{
			QuoteCurrency: "USDT", InitialCash: "10000", MaxOpenPositions: 1,
			Sizing: backtest.PositionSizingPolicy{
				Method: "fixed_risk", RiskBudgetBPS: 100, MaxNotionalBPS: 5000,
				QuantityStep: "0.001", MinimumQuantity: "0.001",
			},
		},
		TradingCosts:  backtest.DefaultTradingCostPolicy(),
		CarryCosts:    backtest.DefaultCarryCostPolicy(),
		EngineVersion: "cip-backtest-integration-v1",
		Performance:   backtest.DefaultPerformancePolicy(),
	}
	fingerprint, err := backtest.FingerprintBacktestInput(input)
	if err != nil {
		t.Fatalf("fingerprint integration input: %v", err)
	}
	return backtest.BacktestRunManifest{
		SchemaVersion: backtest.BacktestRunManifestSchemaVersion,
		RunID:         "integration-run-m13-6-2", Input: input,
		InputFingerprint: fingerprint, Status: backtest.BacktestRunQueued,
		CreatedAt:   time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC),
		Warnings:    []string{"integration fixture"},
		MissingData: []backtest.BacktestMissingData{},
	}
}
