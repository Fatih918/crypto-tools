package database_test

import (
	"context"
	"math/big"
	"os"
	"testing"
	"time"

	"github.com/Fatih918/crypto-tools/internal/marketdata"
	"github.com/Fatih918/crypto-tools/internal/platform/database"
)

func TestMarketDataRepositoryPostgresIntegration(t *testing.T) {
	databaseURL := os.Getenv("CIP_TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("CIP_TEST_DATABASE_URL is not set")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	pool, err := database.Open(ctx, database.PoolConfig{
		URL: databaseURL, MaxConns: 5, MinConns: 0, HealthTimeout: 5 * time.Second,
	})
	if err != nil {
		t.Fatalf("open integration database: %v", err)
	}
	defer pool.Close()

	if err := database.ApplyMigrations(ctx, pool); err != nil {
		t.Fatalf("apply migrations: %v", err)
	}

	repository, err := marketdata.NewRepository(pool)
	if err != nil {
		t.Fatalf("create market data repository: %v", err)
	}

	const (
		assetBaseID  = "10000000-0000-4000-8000-000000000001"
		assetQuoteID = "10000000-0000-4000-8000-000000000002"
		venueID      = "20000000-0000-4000-8000-000000000001"
		instrumentID = "30000000-0000-4000-8000-000000000001"
	)
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), "DELETE FROM cip.market_candles WHERE instrument_id = $1", instrumentID)
		_, _ = pool.Exec(context.Background(), "DELETE FROM cip.instruments WHERE id = $1", instrumentID)
		_, _ = pool.Exec(context.Background(), "DELETE FROM cip.venues WHERE id = $1", venueID)
		_, _ = pool.Exec(context.Background(), "DELETE FROM cip.assets WHERE id IN ($1, $2)", assetBaseID, assetQuoteID)
	})

	if err := repository.CreateAsset(ctx, marketdata.Asset{
		ID: assetBaseID, Kind: "native", Name: "Integration Base", Symbol: "ITB",
	}); err != nil {
		t.Fatalf("create base asset: %v", err)
	}
	if err := repository.CreateAsset(ctx, marketdata.Asset{
		ID: assetQuoteID, Kind: "fiat", Name: "Integration Quote", Symbol: "ITQ",
	}); err != nil {
		t.Fatalf("create quote asset: %v", err)
	}
	if err := repository.CreateVenue(ctx, marketdata.Venue{
		ID: venueID, Code: "cip-integration", Name: "CIP Integration Venue",
	}); err != nil {
		t.Fatalf("create venue: %v", err)
	}
	if err := repository.CreateInstrument(ctx, marketdata.Instrument{
		ID: instrumentID, VenueID: venueID, BaseAssetID: assetBaseID, QuoteAssetID: assetQuoteID,
		MarketType: "spot", VenueSymbol: "ITB-ITQ",
	}); err != nil {
		t.Fatalf("create instrument: %v", err)
	}

	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	first := integrationCandle("40000000-0000-4000-8000-000000000001", instrumentID, start)
	second := integrationCandle("40000000-0000-4000-8000-000000000002", instrumentID, start.Add(2*time.Minute))
	second.IsFinal = false
	nextCursor := "opaque-next-page"
	lastOpen := second.OpenTime
	cursor := marketdata.SyncCursor{
		ProviderID: "integration-provider", InstrumentID: instrumentID, Timeframe: "1m",
		NextCursor: &nextCursor, LastOpenTime: &lastOpen,
	}
	if err := repository.StoreCandleBatch(ctx, []marketdata.Candle{first, second}, cursor); err != nil {
		t.Fatalf("store candle batch: %v", err)
	}

	// Replaying the same observations is idempotent, and finality cannot regress.
	first.IsFinal = true
	if err := repository.StoreCandleBatch(ctx, []marketdata.Candle{first}, cursor); err != nil {
		t.Fatalf("replay candle batch: %v", err)
	}
	first.IsFinal = false
	if err := repository.StoreCandleBatch(ctx, []marketdata.Candle{first}, cursor); err != nil {
		t.Fatalf("store provisional correction: %v", err)
	}

	// Identical replays and finality-only no-op updates must not create correction records.
	var replayRevisionCount int
	if err := pool.QueryRow(ctx, `
		SELECT COUNT(*) FROM cip.market_candle_revisions
		WHERE provider_id = $1 AND instrument_id = $2 AND timeframe = $3 AND open_time = $4
	`, "integration-provider", instrumentID, "1m", start).Scan(&replayRevisionCount); err != nil {
		t.Fatalf("count revisions after replay: %v", err)
	}
	if replayRevisionCount != 0 {
		t.Fatalf("identical replay created %d revisions, want 0", replayRevisionCount)
	}

	// A materially changed historical observation must preserve its previous snapshot.
	first.Close = "102"
	first.High = "103"
	if err := repository.StoreCandleBatch(ctx, []marketdata.Candle{first}, cursor); err != nil {
		t.Fatalf("store corrected historical candle: %v", err)
	}
	var revisionCount int
	var previousClose, replacementClose string
	if err := pool.QueryRow(ctx, `
		SELECT COUNT(*), MIN(previous_snapshot->>'close'), MIN(replacement_snapshot->>'close')
		FROM cip.market_candle_revisions
		WHERE provider_id = $1 AND instrument_id = $2 AND timeframe = $3 AND open_time = $4
	`, "integration-provider", instrumentID, "1m", start).Scan(&revisionCount, &previousClose, &replacementClose); err != nil {
		t.Fatalf("read candle revision history: %v", err)
	}
	previousValue, previousOK := new(big.Rat).SetString(previousClose)
	replacementValue, replacementOK := new(big.Rat).SetString(replacementClose)
	if revisionCount != 1 || !previousOK || !replacementOK ||
		previousValue.Cmp(big.NewRat(101, 1)) != 0 || replacementValue.Cmp(big.NewRat(102, 1)) != 0 {
		t.Fatalf("unexpected candle revision history: count=%d previous=%q replacement=%q", revisionCount, previousClose, replacementClose)
	}
	if _, err := pool.Exec(ctx, `
		UPDATE cip.market_candle_revisions SET recorded_at = NOW()
		WHERE provider_id = $1 AND instrument_id = $2 AND timeframe = $3 AND open_time = $4
	`, "integration-provider", instrumentID, "1m", start); err == nil {
		t.Fatal("revision history UPDATE succeeded, want append-only enforcement")
	}

	candles, err := repository.ListCandles(ctx, marketdata.CandleQuery{
		ProviderID: "integration-provider", InstrumentID: instrumentID, Timeframe: "1m",
		From: start, To: start.Add(3 * time.Minute), FinalOnly: true,
	})
	if err != nil {
		t.Fatalf("list final candles: %v", err)
	}
	if len(candles) != 1 || candles[0].ID != first.ID || !candles[0].IsFinal {
		t.Fatalf("unexpected final candle result: %+v", candles)
	}

	coverage, err := repository.GetCoverage(ctx, "integration-provider", instrumentID, "1m")
	if err != nil {
		t.Fatalf("get coverage: %v", err)
	}
	if coverage == nil || coverage.CandleCount != 2 || !coverage.FirstOpen.Equal(start) || !coverage.LastOpen.Equal(second.OpenTime) {
		t.Fatalf("unexpected coverage: %+v", coverage)
	}

	persistedCursor, err := repository.GetSyncCursor(ctx, "integration-provider", instrumentID, "1m")
	if err != nil {
		t.Fatalf("get sync cursor: %v", err)
	}
	if persistedCursor == nil || persistedCursor.NextCursor == nil || *persistedCursor.NextCursor != nextCursor {
		t.Fatalf("unexpected sync cursor: %+v", persistedCursor)
	}

	missing, err := repository.FindMissingCandleOpenTimes(
		ctx, "integration-provider", instrumentID, "1m", 60, start, start.Add(3*time.Minute),
	)
	if err != nil {
		t.Fatalf("find missing candle timestamps: %v", err)
	}
	if len(missing) != 1 || !missing[0].Equal(start.Add(time.Minute)) {
		t.Fatalf("unexpected missing timestamps: %v", missing)
	}

	// A database-level write failure must roll back every row and cursor change in the batch.
	invalid := integrationCandle("40000000-0000-4000-8000-000000000003", instrumentID, start.Add(3*time.Minute))
	invalid.Open = "not-a-number"
	regressedCursor := marketdata.SyncCursor{
		ProviderID: "integration-provider", InstrumentID: instrumentID, Timeframe: "1m",
		LastOpenTime: &invalid.OpenTime,
	}
	if err := repository.StoreCandleBatch(ctx, []marketdata.Candle{invalid}, regressedCursor); err == nil {
		t.Fatal("expected invalid numeric value to fail database write")
	}

	var storedCount int
	if err := pool.QueryRow(ctx, `
		SELECT COUNT(*) FROM cip.market_candles
		WHERE provider_id = $1 AND instrument_id = $2 AND timeframe = $3
	`, "integration-provider", instrumentID, "1m").Scan(&storedCount); err != nil {
		t.Fatalf("count candles after rollback: %v", err)
	}
	if storedCount != 2 {
		t.Fatalf("stored candle count after rollback = %d, want 2", storedCount)
	}

	persistedCursor, err = repository.GetSyncCursor(ctx, "integration-provider", instrumentID, "1m")
	if err != nil {
		t.Fatalf("reload cursor after rollback: %v", err)
	}
	if persistedCursor == nil || persistedCursor.NextCursor == nil || *persistedCursor.NextCursor != nextCursor {
		t.Fatalf("failed batch changed sync cursor: %+v", persistedCursor)
	}
}

func integrationCandle(id, instrumentID string, openTime time.Time) marketdata.Candle {
	return marketdata.Candle{
		ID: id, InstrumentID: instrumentID, ProviderID: "integration-provider",
		Timeframe: "1m", IntervalSeconds: 60,
		OpenTime: openTime, CloseTime: openTime.Add(time.Minute),
		Open: "100", High: "102", Low: "99", Close: "101", Volume: "12",
		IsFinal: true, QualityStatus: "valid",
	}
}
