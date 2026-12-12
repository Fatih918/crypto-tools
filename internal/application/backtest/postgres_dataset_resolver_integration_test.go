package backtest

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	domain "github.com/Fatih918/crypto-tools/internal/backtest"
	"github.com/Fatih918/crypto-tools/internal/marketdata"
	"github.com/Fatih918/crypto-tools/internal/platform/database"
)

func TestPostgresDatasetResolverIntegration(t *testing.T) {
	databaseURL := os.Getenv("CIP_TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("CIP_TEST_DATABASE_URL is not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	pool, err := database.Open(ctx, database.PoolConfig{
		URL: databaseURL, MaxConns: 3, MinConns: 0, HealthTimeout: 5 * time.Second,
	})
	if err != nil {
		t.Fatalf("open integration database: %v", err)
	}
	defer pool.Close()
	if err := database.ApplyMigrations(ctx, pool); err != nil {
		t.Fatalf("apply migrations: %v", err)
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin fixture transaction: %v", err)
	}
	defer tx.Rollback(ctx)

	const (
		venueID      = "20000000-0000-4000-8000-000000000010"
		baseAssetID  = "20000000-0000-4000-8000-000000000011"
		quoteAssetID = "20000000-0000-4000-8000-000000000012"
		instrumentID = "20000000-0000-4000-8000-000000000100"
		providerID   = "resolver-test-provider"
	)
	for _, fixture := range []struct {
		query string
		args  []any
	}{
		{
			query: "INSERT INTO cip.assets (id, asset_kind, name, symbol) VALUES ($1, 'other', 'Resolver Base', 'RBASE')",
			args:  []any{baseAssetID},
		},
		{
			query: "INSERT INTO cip.assets (id, asset_kind, name, symbol) VALUES ($1, 'other', 'Resolver Quote', 'RQUOTE')",
			args:  []any{quoteAssetID},
		},
		{
			query: "INSERT INTO cip.venues (id, venue_code, name) VALUES ($1, 'resolver_test', 'Resolver Test Venue')",
			args:  []any{venueID},
		},
		{
			query: "INSERT INTO cip.instruments (id, venue_id, base_asset_id, quote_asset_id, market_type, venue_symbol, status) VALUES ($1, $2, $3, $4, 'spot', 'RBASE-RQUOTE', 'active')",
			args:  []any{instrumentID, venueID, baseAssetID, quoteAssetID},
		},
	} {
		if _, err := tx.Exec(ctx, fixture.query, fixture.args...); err != nil {
			t.Fatalf("insert resolver fixture: %v", err)
		}
	}

	start := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	end := start.Add(2 * time.Hour)
	observations := []marketdata.Candle{
		{
			ID: "30000000-0000-4000-8000-000000000001", InstrumentID: instrumentID,
			ProviderID: providerID, Timeframe: "1h", IntervalSeconds: 3600,
			OpenTime: start, CloseTime: start.Add(time.Hour - time.Millisecond),
			Open: "10", High: "12", Low: "9", Close: "11", Volume: "100",
			QuoteVolume: stringPointer("1100"), TradeCount: int64Pointer(10),
			IsFinal: true, QualityStatus: "valid",
		},
		{
			ID: "30000000-0000-4000-8000-000000000002", InstrumentID: instrumentID,
			ProviderID: providerID, Timeframe: "1h", IntervalSeconds: 3600,
			OpenTime: start.Add(time.Hour), CloseTime: end.Add(-time.Millisecond),
			Open: "11", High: "13", Low: "10", Close: "12", Volume: "120",
			IsFinal: true, QualityStatus: "valid",
		},
	}
	for _, candle := range observations {
		if _, err := tx.Exec(ctx, `
			INSERT INTO cip.market_candles (
				id, instrument_id, provider_id, timeframe, interval_seconds,
				open_time, close_time, open, high, low, close, volume,
				quote_volume, trade_count, is_final, quality_status, source_payload_hash
			) VALUES (
				$1, $2, $3, $4, $5, $6, $7,
				$8::numeric, $9::numeric, $10::numeric, $11::numeric, $12::numeric,
				$13::numeric, $14, $15, $16, $17
			)
		`, candle.ID, candle.InstrumentID, candle.ProviderID, candle.Timeframe,
			candle.IntervalSeconds, candle.OpenTime, candle.CloseTime, candle.Open,
			candle.High, candle.Low, candle.Close, candle.Volume, candle.QuoteVolume,
			candle.TradeCount, candle.IsFinal, candle.QualityStatus, candle.SourcePayloadHash); err != nil {
			t.Fatalf("insert resolver candle: %v", err)
		}
	}

	scope := domain.InstrumentScope{
		InstrumentID: instrumentID, VenueID: venueID, MarketType: "spot", Timeframe: "1h",
	}
	expected, err := BuildDatasetSnapshot(providerID, []domain.InstrumentScope{scope},
		domain.EvaluationRange{Start: start, End: end}, observations)
	if err != nil {
		t.Fatalf("build expected dataset: %v", err)
	}
	manifest := datasetResolverManifest(t, providerID, expected.Fingerprint, scope, start, end)
	if err := tx.Commit(ctx); err != nil {
		t.Fatalf("commit resolver fixtures: %v", err)
	}
	defer func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cleanupCancel()
		_, _ = pool.Exec(cleanupCtx, "DELETE FROM cip.market_candles WHERE instrument_id = $1", instrumentID)
		_, _ = pool.Exec(cleanupCtx, "DELETE FROM cip.instruments WHERE id = $1", instrumentID)
		_, _ = pool.Exec(cleanupCtx, "DELETE FROM cip.assets WHERE id IN ($1, $2)", baseAssetID, quoteAssetID)
		_, _ = pool.Exec(cleanupCtx, "DELETE FROM cip.venues WHERE id = $1", venueID)
	}()
	resolver, err := NewPostgresDatasetResolver(pool)
	if err != nil {
		t.Fatalf("create resolver: %v", err)
	}
	resolved, err := resolver.Resolve(ctx, manifest)
	if err != nil {
		t.Fatalf("resolve dataset: %v", err)
	}
	resolvedQuoteVolume := ""
	if len(resolved.Observations) > 0 && resolved.Observations[0].QuoteVolume != nil {
		resolvedQuoteVolume, err = canonicalMarketDecimal("quote volume", *resolved.Observations[0].QuoteVolume)
		if err != nil {
			t.Fatalf("canonicalize resolved quote volume: %v", err)
		}
	}
	if resolved.Fingerprint != expected.Fingerprint || len(resolved.Observations) != 2 ||
		len(resolved.PortfolioCandles) != 2 || resolvedQuoteVolume != "1100" ||
		resolved.Observations[0].TradeCount == nil || *resolved.Observations[0].TradeCount != 10 {
		t.Fatalf("unexpected resolved dataset: %+v", resolved)
	}

	limitedResolver, err := NewPostgresDatasetResolverWithConfig(pool, PostgresDatasetResolverConfig{MaxCandles: 1})
	if err != nil {
		t.Fatalf("create limited resolver: %v", err)
	}
	if _, err := limitedResolver.Resolve(ctx, manifest); !errors.Is(err, ErrDatasetTooLarge) {
		t.Fatalf("over-budget resolver error = %v, want ErrDatasetTooLarge", err)
	}

	if _, err := pool.Exec(ctx, "UPDATE cip.market_candles SET volume = 121 WHERE id = $1", observations[1].ID); err != nil {
		t.Fatalf("mutate fixture candle: %v", err)
	}
	if _, err := resolver.Resolve(ctx, manifest); !errors.Is(err, ErrDatasetFingerprintMismatch) {
		t.Fatalf("changed dataset error = %v, want ErrDatasetFingerprintMismatch", err)
	}

	wrongScope := scope
	wrongScope.VenueID = "20000000-0000-4000-8000-000000000099"
	wrongManifest := datasetResolverManifest(t, providerID, expected.Fingerprint, wrongScope, start, end)
	if _, err := resolver.Resolve(ctx, wrongManifest); !errors.Is(err, ErrDatasetScopeMismatch) {
		t.Fatalf("wrong canonical scope error = %v, want ErrDatasetScopeMismatch", err)
	}
}

func datasetResolverManifest(t *testing.T, providerID, datasetFingerprint string, scope domain.InstrumentScope, start, end time.Time) domain.BacktestRunManifest {
	t.Helper()
	input := domain.BacktestReproducibilityInput{
		Strategy: domain.StrategyConfiguration{
			Identity:   domain.StrategyIdentity{ID: "resolver-test-strategy", Version: 1},
			Parameters: []byte("{\"lookback\":14}"),
		},
		Dataset: domain.DatasetIdentity{
			ID: "resolver-test-dataset", Fingerprint: datasetFingerprint, ProviderID: providerID,
		},
		Scopes:         []domain.InstrumentScope{scope},
		Range:          domain.EvaluationRange{Start: start, End: end},
		UniversePolicy: "fixed-universe-v1",
		Execution:      domain.DefaultExecutionPolicy(),
		Portfolio: domain.PortfolioConfig{
			QuoteCurrency: "RQUOTE", InitialCash: "10000", MaxOpenPositions: 1,
			Sizing: domain.PositionSizingPolicy{
				Method: "fixed_risk", RiskBudgetBPS: 100, MaxNotionalBPS: 5000,
				QuantityStep: "0.001", MinimumQuantity: "0.001",
			},
		},
		TradingCosts:  domain.DefaultTradingCostPolicy(),
		CarryCosts:    domain.DefaultCarryCostPolicy(),
		EngineVersion: domain.BacktestEngineVersionV1,
		Performance:   domain.DefaultPerformancePolicy(),
	}
	inputFingerprint, err := domain.FingerprintBacktestInput(input)
	if err != nil {
		t.Fatalf("fingerprint resolver manifest: %v", err)
	}
	return domain.BacktestRunManifest{
		SchemaVersion: domain.BacktestRunManifestSchemaVersion,
		RunID:         "resolver-test-run", Input: input, InputFingerprint: inputFingerprint,
		Status: domain.BacktestRunQueued, CreatedAt: time.Now().UTC(),
		Warnings: []string{}, MissingData: []domain.BacktestMissingData{},
	}
}

func stringPointer(value string) *string { return &value }
func int64Pointer(value int64) *int64    { return &value }
