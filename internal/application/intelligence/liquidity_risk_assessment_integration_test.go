package intelligenceapp

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/Fatih918/crypto-tools/internal/intelligence"
	"github.com/Fatih918/crypto-tools/internal/marketdata"
	"github.com/Fatih918/crypto-tools/internal/platform/database"
)

func TestLiquidityRiskAssessmentServicePostgresIntegration(t *testing.T) {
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

	marketRepository, err := marketdata.NewRepository(pool)
	if err != nil {
		t.Fatalf("create market data repository: %v", err)
	}

	const (
		assetID      = "61000000-0000-4000-8000-000000000001"
		quoteAssetID = "61000000-0000-4000-8000-000000000002"
		venueID      = "62000000-0000-4000-8000-000000000001"
		instrumentID = "63000000-0000-4000-8000-000000000001"
		candleAID    = "64000000-0000-4000-8000-000000000001"
		candleBID    = "64000000-0000-4000-8000-000000000002"
		snapshotID   = "65000000-0000-4000-8000-000000000001"
	)
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), "DELETE FROM cip.market_candles WHERE instrument_id = $1", instrumentID)
		_, _ = pool.Exec(context.Background(), "DELETE FROM cip.instruments WHERE id = $1", instrumentID)
		_, _ = pool.Exec(context.Background(), "DELETE FROM cip.venues WHERE id = $1", venueID)
		_, _ = pool.Exec(context.Background(), "DELETE FROM cip.assets WHERE id IN ($1, $2)", assetID, quoteAssetID)
	})

	if err := marketRepository.CreateAsset(ctx, marketdata.Asset{
		ID: assetID, Kind: "token", Name: "Liquidity Integration Asset", Symbol: "LIA",
	}); err != nil {
		t.Fatalf("create base asset: %v", err)
	}
	if err := marketRepository.CreateAsset(ctx, marketdata.Asset{
		ID: quoteAssetID, Kind: "fiat", Name: "Liquidity Integration Quote", Symbol: "LIQ",
	}); err != nil {
		t.Fatalf("create quote asset: %v", err)
	}
	if err := marketRepository.CreateVenue(ctx, marketdata.Venue{
		ID: venueID, Code: "cip-liquidity-integration", Name: "CIP Liquidity Integration",
	}); err != nil {
		t.Fatalf("create venue: %v", err)
	}
	if err := marketRepository.CreateInstrument(ctx, marketdata.Instrument{
		ID: instrumentID, VenueID: venueID, BaseAssetID: assetID, QuoteAssetID: quoteAssetID,
		MarketType: "spot", VenueSymbol: "LIA-LIQ",
	}); err != nil {
		t.Fatalf("create instrument: %v", err)
	}

	from := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	quoteA, quoteB := "100.25", "25.00"
	tradesA, tradesB := int64(10), int64(20)
	candles := []marketdata.Candle{
		{
			ID: candleAID, InstrumentID: instrumentID, ProviderID: "integration-provider",
			Timeframe: "1m", IntervalSeconds: 60, OpenTime: from, CloseTime: from.Add(time.Minute),
			Open: "10", High: "11", Low: "9", Close: "10.5", Volume: "12",
			QuoteVolume: &quoteA, TradeCount: &tradesA, IsFinal: true, QualityStatus: "valid",
		},
		{
			ID: candleBID, InstrumentID: instrumentID, ProviderID: "integration-provider",
			Timeframe: "1m", IntervalSeconds: 60, OpenTime: from.Add(time.Minute), CloseTime: from.Add(2 * time.Minute),
			Open: "10.5", High: "12", Low: "10", Close: "11", Volume: "8",
			QuoteVolume: &quoteB, TradeCount: &tradesB, IsFinal: true, QualityStatus: "valid",
		},
	}
	lastOpen := candles[1].OpenTime
	if err := marketRepository.StoreCandleBatch(ctx, candles, marketdata.SyncCursor{
		ProviderID: "integration-provider", InstrumentID: instrumentID, Timeframe: "1m",
		LastOpenTime: &lastOpen,
	}); err != nil {
		t.Fatalf("persist fixture candles: %v", err)
	}

	windowService, err := NewLiquidityWindowService(marketRepository)
	if err != nil {
		t.Fatalf("create liquidity window service: %v", err)
	}

	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin snapshot transaction: %v", err)
	}
	defer tx.Rollback(ctx)

	snapshotRepository, err := database.NewRiskAssessmentSnapshotRepository(tx)
	if err != nil {
		t.Fatalf("create snapshot repository: %v", err)
	}
	service, err := NewLiquidityRiskAssessmentService(windowService, snapshotRepository)
	if err != nil {
		t.Fatalf("create liquidity risk assessment service: %v", err)
	}

	provenance := intelligence.SourceProvenance{
		SourceID: "binance-market-data", Reference: "integration:lia-liq:1m",
		ObservedAt: from, RetrievedAt: from.Add(30 * time.Second),
	}
	windowRequest := LiquidityWindowRequest{
		ProviderID: "integration-provider", InstrumentID: instrumentID,
		Timeframe: "1m", IntervalSeconds: 60, From: from, To: from.Add(2 * time.Minute),
		Provenance: provenance,
	}
	request := LiquidityRiskAssessmentRequest{
		SnapshotID: snapshotID, AssetID: assetID, GeneratedAt: from.Add(3 * time.Minute),
		Policy: intelligence.RiskAssessmentPolicy{
			Version:    "liquidity-integration-v1",
			Dimensions: []intelligence.RiskDimensionPolicy{{
				Dimension: intelligence.DimensionLiquidity, WeightBPS: 10000,
				RequiredMetrics: []string{
					intelligence.LiquidityMetricQuoteTurnover,
					intelligence.LiquidityMetricTradeCount,
				},
				MinimumCoverageBPS: 10000,
			}},
			MinimumOverallCoverageBPS: 10000,
			SeverityPoints:            intelligence.SeverityPoints{
				Informational: 0, Low: 2000, Medium: 5000, High: 7500, Critical: 10000,
			},
			UnavailableEvidence: intelligence.UnavailableEvidencePolicy{
				Missing:     intelligence.UnavailableExcludeFromDimensionScore,
				Stale:       intelligence.UnavailableExcludeFromDimensionScore,
				Unsupported: intelligence.UnavailableInvalidateDimension,
				Conflicted:  intelligence.UnavailableInvalidateDimension,
			},
		},
		Source: intelligence.SourceDescriptor{
			ID: "binance-market-data", Name: "Integration market data",
			Capabilities: []intelligence.SourceCapability{intelligence.CapabilityMarketLiquidity},
		},
		Capability: intelligence.CapabilityDeclaration{
			Capability: intelligence.CapabilityMarketLiquidity, Status: intelligence.CapabilitySupported,
		},
		Window: windowRequest,
		FreshnessPolicy: intelligence.LiquidityFreshnessPolicy{
			AsOf: from.Add(3 * time.Minute), MaxSourceAge: time.Hour,
			MaxRetrievalAge: time.Hour, MaxCandleAge: time.Hour,
		},
		EvidenceIDPrefix: "liquidity-integration",
		SeverityPolicy: intelligence.LiquidityMetricSeverityPolicy{
			QuoteTurnover: intelligence.SeverityLow, TradeCount: intelligence.SeverityMedium,
		},
	}

	result, err := service.Create(ctx, request)
	if err != nil {
		t.Fatalf("create persisted liquidity risk assessment: %v", err)
	}
	if result.Snapshot.ID != snapshotID {
		t.Fatalf("snapshot ID = %q, want %q", result.Snapshot.ID, snapshotID)
	}
	if result.Mapping.Metrics.QuoteTurnover != "125.25" || result.Mapping.Metrics.TradeCountTotal != "30" {
		t.Fatalf("unexpected mapped liquidity totals: %+v", result.Mapping.Metrics)
	}
	if result.Mapping.Freshness.Status != intelligence.LiquidityFreshnessFresh {
		t.Fatalf("freshness = %q, want fresh", result.Mapping.Freshness.Status)
	}
	if result.Snapshot.Snapshot.Evaluation.Status != intelligence.AssessmentComplete {
		t.Fatalf("assessment status = %q, want complete", result.Snapshot.Snapshot.Evaluation.Status)
	}

	stored, err := snapshotRepository.Get(ctx, snapshotID)
	if err != nil {
		t.Fatalf("read persisted snapshot: %v", err)
	}
	if stored.SHA256 != result.Snapshot.SHA256 ||
		stored.Snapshot.Evaluation.ScoreBPS == nil ||
		*stored.Snapshot.Evaluation.ScoreBPS != *result.Snapshot.Snapshot.Evaluation.ScoreBPS {
		t.Fatalf("persisted snapshot differs from created result: stored=%+v created=%+v", stored, result.Snapshot)
	}

	// Roll back the snapshot transaction after verifying the persisted round-trip.
	// This keeps the integration fixture isolated while exercising real PostgreSQL writes.
}
