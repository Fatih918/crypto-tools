package experiment

import (
	"strings"
	"testing"
	"time"

	"github.com/Fatih918/crypto-tools/internal/backtest"
)

func marketRegimeReportFixture(t *testing.T, entryAt time.Time) (backtest.BacktestRunManifest, backtest.PortfolioSimulationResult, MarketRegimeArtifact) {
	t.Helper()
	start := time.Date(2026, 12, 1, 3, 0, 0, 0, time.UTC)
	input := backtest.BacktestReproducibilityInput{
		Strategy: backtest.StrategyConfiguration{
			Identity:   backtest.StrategyIdentity{ID: "fixture-strategy", Version: 1},
			Parameters: []byte(`{}`),
		},
		Dataset: backtest.DatasetIdentity{
			ID: "fixture-dataset", Fingerprint: strings.Repeat("a", 64), ProviderID: "binance_spot",
		},
		Scopes: []backtest.InstrumentScope{{
			InstrumentID: "BTCUSDT", VenueID: "binance", MarketType: "spot", Timeframe: "1h",
		}},
		Range:          backtest.EvaluationRange{Start: start, End: start.Add(24 * time.Hour)},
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
		EngineVersion: backtest.BacktestEngineVersionV1,
		Performance:   backtest.DefaultPerformancePolicy(),
	}
	inputFingerprint, err := backtest.FingerprintBacktestInput(input)
	if err != nil {
		t.Fatalf("FingerprintBacktestInput: %v", err)
	}
	createdAt := start.Add(-time.Hour)
	startedAt := createdAt.Add(time.Minute)
	finishedAt := start.Add(25 * time.Hour)
	manifest := backtest.BacktestRunManifest{
		SchemaVersion: backtest.BacktestRunManifestSchemaVersion,
		RunID:         "00000000-0000-4000-8000-000000000001",
		Input:         input, InputFingerprint: inputFingerprint, Status: backtest.BacktestRunSucceeded,
		CreatedAt: createdAt, StartedAt: &startedAt, FinishedAt: &finishedAt,
		Warnings: []string{}, MissingData: []backtest.BacktestMissingData{},
	}
	trade := backtest.TradeRecord{
		TradeID: "trade-1", RunID: manifest.RunID, InstrumentID: "BTCUSDT", Timeframe: "1h",
		Side: backtest.OutcomeSideLong, Quantity: "1", EntryPrice: "100", ExitPrice: "110",
		ExecutedEntryPrice: "100", ExecutedExitPrice: "110",
		EntryFee: "0", ExitFee: "0", EntrySpreadCost: "0", ExitSpreadCost: "0",
		EntrySlippageCost: "0", ExitSlippageCost: "0", TotalTradingCost: "0",
		TotalCarryCost: "0", InitialRiskAmount: "5", EntryAt: entryAt,
		ExitAt: entryAt.Add(time.Hour), ExitReason: "take_profit", GrossPnL: "10", NetPnL: "10",
	}
	simulation := backtest.PortfolioSimulationResult{
		RunID: manifest.RunID, DatasetFingerprint: input.Dataset.Fingerprint,
		TradingCosts: input.TradingCosts, CarryCosts: input.CarryCosts,
		Trades: []backtest.TradeRecord{trade}, Equity: []backtest.PortfolioEquityPoint{},
		CarryRecords: []backtest.PortfolioCarryRecord{}, Rejections: []backtest.PortfolioOrderRejection{},
	}
	artifact := marketRegimeArtifactFixture(t)
	return manifest, simulation, artifact
}

func TestBuildMarketRegimePerformanceReportUsesLatestNonFutureArtifact(t *testing.T) {
	entryAt := time.Date(2026, 12, 1, 3, 0, 0, 0, time.UTC)
	manifest, simulation, artifact := marketRegimeReportFixture(t, entryAt)
	report, err := BuildMarketRegimePerformanceReport(manifest, simulation, strings.Repeat("b", 64), artifact.PolicyFingerprint, []MarketRegimeArtifact{artifact})
	if err != nil {
		t.Fatalf("BuildMarketRegimePerformanceReport: %v", err)
	}
	if err := report.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	if report.Coverage.TradeCount != 1 || report.Coverage.ClassifiedTradeCount != 1 ||
		report.Coverage.ClassificationCoveragePercent != "100" || report.Coverage.Status != "complete" {
		t.Fatalf("unexpected coverage: %+v", report.Coverage)
	}
	if len(report.Segments) != 3 {
		t.Fatalf("got %d segments, want trend/volatility/liquidity", len(report.Segments))
	}
	for _, segment := range report.Segments {
		if segment.SampleCount != 1 || segment.WinCount != 1 || segment.NetPnL != "10" ||
			segment.AverageRealizedR != "2" || segment.DateCoverageStart.IsZero() ||
			segment.DateCoverageEnd.IsZero() || segment.DataQualityStatus != "sufficient" {
			t.Fatalf("unexpected segment: %+v", segment)
		}
	}
}

func TestBuildMarketRegimePerformanceReportDoesNotUseFutureArtifact(t *testing.T) {
	entryAt := time.Date(2026, 12, 1, 3, 0, 0, 0, time.UTC)
	manifest, simulation, artifact := marketRegimeReportFixture(t, entryAt)
	futureAt := entryAt.Add(time.Hour)
	observations := []MarketRegimeObservation{
		{ClosedAt: entryAt.Add(-2 * time.Hour), High: "101", Low: "99", Close: "100", QuoteVolume: "1000"},
		{ClosedAt: entryAt.Add(-time.Hour), High: "102", Low: "100", Close: "101", QuoteVolume: "1200"},
		{ClosedAt: entryAt, High: "103", Low: "101", Close: "102", QuoteVolume: "1400"},
	}
	futureClassification, err := BuildMarketRegime(artifact.DatasetFingerprint, futureAt, observations, artifact.Classification.Policy)
	if err != nil {
		t.Fatalf("Build future classification: %v", err)
	}
	futureArtifact, err := BuildMarketRegimeArtifact(artifact.ProviderID, artifact.InstrumentID, artifact.Timeframe, futureClassification)
	if err != nil {
		t.Fatalf("Build future artifact: %v", err)
	}
	report, err := BuildMarketRegimePerformanceReport(manifest, simulation, strings.Repeat("b", 64), artifact.PolicyFingerprint, []MarketRegimeArtifact{futureArtifact})
	if err != nil {
		t.Fatalf("BuildMarketRegimePerformanceReport: %v", err)
	}
	if report.Coverage.MissingArtifactCount != 1 || report.Coverage.ClassifiedTradeCount != 0 ||
		report.Coverage.Status != "unavailable" || len(report.Segments) != 0 {
		t.Fatalf("future artifact was incorrectly attributed: %+v", report)
	}
}

func TestBuildMarketRegimePerformanceReportMarksStaleArtifact(t *testing.T) {
	entryAt := time.Date(2026, 12, 1, 5, 0, 0, 0, time.UTC)
	manifest, simulation, artifact := marketRegimeReportFixture(t, entryAt)
	report, err := BuildMarketRegimePerformanceReport(manifest, simulation, strings.Repeat("b", 64), artifact.PolicyFingerprint, []MarketRegimeArtifact{artifact})
	if err != nil {
		t.Fatalf("BuildMarketRegimePerformanceReport: %v", err)
	}
	if report.Coverage.StaleArtifactCount != 1 || report.Coverage.ClassifiedTradeCount != 0 ||
		report.Coverage.Status != "unavailable" {
		t.Fatalf("stale artifact was incorrectly attributed: %+v", report.Coverage)
	}
}

func TestMarketRegimePerformanceReportRejectsAggregateTampering(t *testing.T) {
	entryAt := time.Date(2026, 12, 1, 3, 0, 0, 0, time.UTC)
	manifest, simulation, artifact := marketRegimeReportFixture(t, entryAt)
	report, err := BuildMarketRegimePerformanceReport(manifest, simulation, strings.Repeat("b", 64), artifact.PolicyFingerprint, []MarketRegimeArtifact{artifact})
	if err != nil {
		t.Fatalf("BuildMarketRegimePerformanceReport: %v", err)
	}
	report.Segments[0].NetPnL = "999"
	if err := report.Validate(); err == nil {
		t.Fatal("tampered segment aggregate was accepted")
	}
}
