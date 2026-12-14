package backtest

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"testing"
	"time"

	domain "github.com/Fatih918/crypto-tools/internal/backtest"
	"github.com/Fatih918/crypto-tools/internal/jobs"
	"github.com/Fatih918/crypto-tools/internal/marketdata"
	"github.com/Fatih918/crypto-tools/internal/platform/database"
	"github.com/Fatih918/crypto-tools/internal/workersupervisor"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestPostgresInverseHeadShouldersWorkerAcceptance(t *testing.T) {
	databaseURL := os.Getenv("CIP_TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("CIP_TEST_DATABASE_URL is not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	pool, err := database.Open(ctx, database.PoolConfig{
		URL: databaseURL, MaxConns: 10, MinConns: 0, HealthTimeout: 5 * time.Second,
	})
	if err != nil {
		t.Fatalf("open integration database: %v", err)
	}
	defer pool.Close()

	lockConn, err := pool.Acquire(ctx)
	if err != nil {
		t.Fatalf("acquire integration lock connection: %v", err)
	}
	if _, err := lockConn.Exec(ctx, "SELECT pg_advisory_lock($1)", submissionIntegrationLockID); err != nil {
		lockConn.Release()
		t.Fatalf("acquire integration test lock: %v", err)
	}
	defer func() {
		unlockCtx, unlockCancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer unlockCancel()
		_, _ = lockConn.Exec(unlockCtx, "SELECT pg_advisory_unlock($1)", submissionIntegrationLockID)
		lockConn.Release()
	}()
	if err := database.ApplyMigrations(ctx, pool); err != nil {
		t.Fatalf("apply migrations: %v", err)
	}
	if _, err := pool.Exec(ctx, "TRUNCATE TABLE cip.compute_jobs"); err != nil {
		t.Fatalf("reset dedicated integration queue: %v", err)
	}

	providerID, scope, start, end, observations := insertInverseHeadShouldersAcceptanceFixture(t, ctx, pool)
	snapshot, err := BuildDatasetSnapshot(providerID, []domain.InstrumentScope{scope},
		domain.EvaluationRange{Start: start, End: end}, observations)
	if err != nil {
		t.Fatalf("build immutable acceptance snapshot: %v", err)
	}
	manifest := datasetResolverManifest(t, providerID, snapshot.Fingerprint, scope, start, end)
	manifest.RunID = acceptanceRunID()
	manifest.Input.Strategy.Identity = domain.StrategyIdentity{
		ID: InverseHeadShouldersStrategyID, Version: InverseHeadShouldersStrategyVersion,
	}
	manifest.Input.Strategy.ImplementationID = InverseHeadShouldersImplementation
	manifest.Input.Strategy.Parameters = json.RawMessage("{}")
	manifest.InputFingerprint, err = domain.FingerprintBacktestInput(manifest.Input)
	if err != nil {
		t.Fatalf("fingerprint inverse head-and-shoulders manifest: %v", err)
	}

	submitter, err := NewSubmissionService(pool, jobs.DefaultMaxPendingJobs)
	if err != nil {
		t.Fatalf("create backtest submission service: %v", err)
	}
	submission, err := submitter.Submit(ctx, SubmissionRequest{
		Manifest: manifest, CorrelationID: manifest.RunID, MaxAttempts: 1,
	})
	if err != nil {
		t.Fatalf("submit inverse head-and-shoulders backtest: %v", err)
	}
	runRepository, err := database.NewBacktestRunRepository(pool)
	if err != nil {
		t.Fatalf("create backtest run repository: %v", err)
	}
	jobRepository, err := jobs.NewRepository(pool)
	if err != nil {
		t.Fatalf("create compute job repository: %v", err)
	}
	resultRepository, err := database.NewBacktestResultRepository(pool)
	if err != nil {
		t.Fatalf("create backtest result repository: %v", err)
	}
	resolver, err := NewPostgresDatasetResolverWithConfig(pool, PostgresDatasetResolverConfig{MaxCandles: 50_000})
	if err != nil {
		t.Fatalf("create PostgreSQL dataset resolver: %v", err)
	}
	registry := NewStrategyExecutorRegistry()
	if err := registry.Register(NewInverseHeadShouldersV1Executor()); err != nil {
		t.Fatalf("register exact reference strategy: %v", err)
	}
	pipeline, err := NewExecutionPipeline(runRepository, resolver, registry)
	if err != nil {
		t.Fatalf("create execution pipeline: %v", err)
	}
	startFinalizer, err := NewStartFinalizationService(pool)
	if err != nil {
		t.Fatalf("create start finalizer: %v", err)
	}
	successFinalizer, err := NewSuccessFinalizationService(pool)
	if err != nil {
		t.Fatalf("create success finalizer: %v", err)
	}
	failureFinalizer, err := NewFailureFinalizationService(pool)
	if err != nil {
		t.Fatalf("create failure finalizer: %v", err)
	}
	handler, err := NewManagedHandler(pipeline, startFinalizer, successFinalizer, failureFinalizer)
	if err != nil {
		t.Fatalf("create managed backtest handler: %v", err)
	}
	supervisor, err := workersupervisor.New(jobRepository, acceptanceUnusedExecutor{}, workersupervisor.Config{
		WorkerID:      "m14-3-inverse-head-shoulders-acceptance",
		LeaseDuration: 5 * time.Second, HeartbeatInterval: 500 * time.Millisecond,
		PollInterval: 10 * time.Millisecond, RetryDelay: 20 * time.Millisecond,
		ManagedHandlers: map[string]workersupervisor.ManagedJobHandler{
			BacktestExecuteJobType: handler,
		},
	})
	if err != nil {
		t.Fatalf("create real worker supervisor: %v", err)
	}
	workerCtx, stopWorker := context.WithCancel(ctx)
	workerDone := make(chan error, 1)
	go func() { workerDone <- supervisor.Run(workerCtx) }()

	deadline := time.Now().Add(30 * time.Second)
	var terminalJob jobs.Job
	for time.Now().Before(deadline) {
		terminalJob, err = jobRepository.Get(ctx, submission.JobID)
		if err == nil && (terminalJob.Status == "succeeded" || terminalJob.Status == "failed" || terminalJob.Status == "cancelled") {
			break
		}
		select {
		case workerErr := <-workerDone:
			stopWorker()
			t.Fatalf("worker stopped before strategy job finalized: %v", workerErr)
		case <-time.After(20 * time.Millisecond):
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
	if terminalJob.Status != "succeeded" || terminalJob.Attempts != 1 {
		t.Fatalf("inverse head-and-shoulders worker job = %+v", terminalJob)
	}
	persistedRun, err := runRepository.Get(ctx, manifest.RunID)
	if err != nil {
		t.Fatalf("read persisted strategy run: %v", err)
	}
	if persistedRun.Status != domain.BacktestRunSucceeded ||
		persistedRun.InputFingerprint != manifest.InputFingerprint ||
		persistedRun.Input.Dataset.Fingerprint != snapshot.Fingerprint {
		t.Fatalf("persisted run lost terminal state or immutable fingerprints: %+v", persistedRun)
	}
	result, _, err := resultRepository.Get(ctx, manifest.RunID)
	if err != nil {
		t.Fatalf("reconstruct and verify persisted strategy result: %v", err)
	}
	if result.DatasetFingerprint != snapshot.Fingerprint {
		t.Fatalf("persisted strategy result dataset fingerprint = %q, want %q", result.DatasetFingerprint, snapshot.Fingerprint)
	}
	if len(result.Trades) != 1 {
		t.Fatalf("persisted strategy produced %d trades, want exactly 1: %+v", len(result.Trades), result.Trades)
	}
	if result.Trades[0].InstrumentID != scope.InstrumentID ||
		!result.Trades[0].EntryAt.Equal(observations[19].OpenTime) {
		t.Fatalf("persisted trade does not use the exact next-candle open: %+v", result.Trades[0])
	}
	summary, err := resultRepository.ReadSummary(ctx, manifest.RunID)
	if err != nil {
		t.Fatalf("read persisted result summary: %v", err)
	}
	if summary.ResultFingerprint == "" || summary.EquityPointCount == 0 {
		t.Fatalf("persisted result summary lacks reproducibility evidence: %+v", summary)
	}
}

func insertInverseHeadShouldersAcceptanceFixture(
	t *testing.T,
	ctx context.Context,
	pool *pgxpool.Pool,
) (string, domain.InstrumentScope, time.Time, time.Time, []marketdata.Candle) {
	t.Helper()
	suffix := time.Now().UTC().UnixNano() % 1_000_000_000_000
	newID := func(offset int64) string {
		return fmt.Sprintf("7c000000-0000-4000-8000-%012d", (suffix+offset)%1_000_000_000_000)
	}
	providerID := fmt.Sprintf("m143-ihs-acceptance-%d", suffix)
	venueID, baseAssetID, quoteAssetID, instrumentID := newID(1), newID(2), newID(3), newID(4)
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin inverse head-and-shoulders fixture: %v", err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	fixtures := []struct {
		query string
		args  []any
	}{
		{"INSERT INTO cip.assets (id, asset_kind, name, symbol) VALUES ($1, 'other', $2, $3)", []any{baseAssetID, "IHS Acceptance Base", "IHSB" + fmt.Sprint(suffix)}},
		{"INSERT INTO cip.assets (id, asset_kind, name, symbol) VALUES ($1, 'other', $2, $3)", []any{quoteAssetID, "IHS Acceptance Quote", "IHSQ" + fmt.Sprint(suffix)}},
		{"INSERT INTO cip.venues (id, venue_code, name) VALUES ($1, $2, $3)", []any{venueID, providerID, "IHS Acceptance Venue"}},
		{"INSERT INTO cip.instruments (id, venue_id, base_asset_id, quote_asset_id, market_type, venue_symbol, status) VALUES ($1, $2, $3, $4, 'spot', $5, 'active')", []any{instrumentID, venueID, baseAssetID, quoteAssetID, "IHS-ACCEPTANCE"}},
	}
	for _, fixture := range fixtures {
		if _, err := tx.Exec(ctx, fixture.query, fixture.args...); err != nil {
			t.Fatalf("insert inverse head-and-shoulders identity fixture: %v", err)
		}
	}
	start := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	end := start.Add(22 * time.Hour)
	observations := inverseHeadShouldersAcceptanceCandles(instrumentID, providerID, start)
	for _, candle := range observations {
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
			t.Fatalf("insert inverse head-and-shoulders candle: %v", err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatalf("commit inverse head-and-shoulders fixture: %v", err)
	}
	scope := domain.InstrumentScope{
		InstrumentID: instrumentID, VenueID: venueID, MarketType: "spot", Timeframe: "1h",
	}
	return providerID, scope, start, end, observations
}

func inverseHeadShouldersAcceptanceCandles(instrumentID, providerID string, start time.Time) []marketdata.Candle {
	suffix := time.Now().UTC().UnixNano() % 1_000_000_000_000
	candles := make([]marketdata.Candle, 22)
	for i := range candles {
		openTime := start.Add(time.Duration(i) * time.Hour)
		candles[i] = marketdata.Candle{
			ID: fmt.Sprintf("7d000000-0000-4000-8000-%012d", (suffix+int64(i))%1_000_000_000_000), InstrumentID: instrumentID,
			ProviderID: providerID, Timeframe: "1h", IntervalSeconds: 3600,
			OpenTime: openTime, CloseTime: openTime.Add(time.Hour - time.Millisecond),
			Open: "100", High: "101", Low: "99", Close: "100", Volume: "1",
			IsFinal: true, QualityStatus: "valid",
		}
	}
	candles[3].Low = "95"
	candles[6].High = "110"
	candles[9].Low = "90"
	candles[12].High = "111"
	candles[15].Low = "96"
	candles[18].Open, candles[18].High, candles[18].Low, candles[18].Close = "112", "114", "111", "113"
	candles[19].Open, candles[19].High, candles[19].Low, candles[19].Close = "113", "115", "112", "114"
	return candles
}
