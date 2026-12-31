package experiment

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/Fatih918/crypto-tools/internal/backtest"
	domainexperiment "github.com/Fatih918/crypto-tools/internal/experiment"
)

type marketRegimeReportRunStub struct {
	manifest backtest.BacktestRunManifest
	err      error
}

func (s marketRegimeReportRunStub) Get(context.Context, string) (backtest.BacktestRunManifest, error) {
	return s.manifest, s.err
}

type marketRegimeReportResultStub struct {
	simulation  backtest.PortfolioSimulationResult
	fingerprint string
	err         error
	calls       int
}

func (s *marketRegimeReportResultStub) GetWithFingerprint(context.Context, string) (backtest.PortfolioSimulationResult, backtest.PerformanceMetrics, string, error) {
	s.calls++
	return s.simulation, backtest.PerformanceMetrics{}, s.fingerprint, s.err
}

type marketRegimeReportArtifactStub struct {
	artifacts []domainexperiment.MarketRegimeArtifact
	calls     int
}

func (s *marketRegimeReportArtifactStub) ListForScope(_ context.Context, providerID, instrumentID, timeframe, policyFingerprint string, from, to time.Time, limit int) ([]domainexperiment.MarketRegimeArtifact, error) {
	s.calls++
	if providerID != "binance_spot" || instrumentID != "BTCUSDT" || timeframe != "1h" ||
		policyFingerprint != s.artifacts[0].PolicyFingerprint || !from.Before(to) || limit != marketRegimeReportArtifactLimit {
		return nil, context.Canceled
	}
	return s.artifacts, nil
}

func marketRegimeReportServiceFixture(t *testing.T) (backtest.BacktestRunManifest, backtest.PortfolioSimulationResult, domainexperiment.MarketRegimeArtifact) {
	t.Helper()
	start := time.Date(2026, 12, 1, 3, 0, 0, 0, time.UTC)
	input := backtest.BacktestReproducibilityInput{
		Strategy: backtest.StrategyConfiguration{
			Identity:   backtest.StrategyIdentity{ID: "fixture-strategy", Version: 1},
			Parameters: []byte(`{}`),
		},
		Dataset:        backtest.DatasetIdentity{ID: "fixture-dataset", Fingerprint: strings.Repeat("a", 64), ProviderID: "binance_spot"},
		Scopes:         []backtest.InstrumentScope{{InstrumentID: "BTCUSDT", VenueID: "binance", MarketType: "spot", Timeframe: "1h"}},
		Range:          backtest.EvaluationRange{Start: start, End: start.Add(24 * time.Hour)},
		UniversePolicy: "fixed-universe-v1", Execution: backtest.DefaultExecutionPolicy(),
		Portfolio: backtest.PortfolioConfig{
			QuoteCurrency: "USDT", InitialCash: "10000", MaxOpenPositions: 1,
			Sizing: backtest.PositionSizingPolicy{Method: "fixed_risk", RiskBudgetBPS: 100, MaxNotionalBPS: 5000, QuantityStep: "0.001", MinimumQuantity: "0.001"},
		},
		TradingCosts: backtest.DefaultTradingCostPolicy(), CarryCosts: backtest.DefaultCarryCostPolicy(),
		EngineVersion: backtest.BacktestEngineVersionV1, Performance: backtest.DefaultPerformancePolicy(),
	}
	inputFP, err := backtest.FingerprintBacktestInput(input)
	if err != nil {
		t.Fatal(err)
	}
	createdAt, startedAt, finishedAt := start.Add(-time.Hour), start.Add(-time.Minute), start.Add(25*time.Hour)
	manifest := backtest.BacktestRunManifest{
		SchemaVersion: backtest.BacktestRunManifestSchemaVersion, RunID: "00000000-0000-4000-8000-000000000001",
		Input: input, InputFingerprint: inputFP, Status: backtest.BacktestRunSucceeded,
		CreatedAt: createdAt, StartedAt: &startedAt, FinishedAt: &finishedAt,
		Warnings: []string{}, MissingData: []backtest.BacktestMissingData{},
	}
	trade := backtest.TradeRecord{
		TradeID: "trade-1", RunID: manifest.RunID, InstrumentID: "BTCUSDT", Timeframe: "1h",
		Side: backtest.OutcomeSideLong, Quantity: "1", EntryPrice: "100", ExitPrice: "110",
		ExecutedEntryPrice: "100", ExecutedExitPrice: "110",
		EntryFee: "0", ExitFee: "0", EntrySpreadCost: "0", ExitSpreadCost: "0",
		EntrySlippageCost: "0", ExitSlippageCost: "0", TotalTradingCost: "0",
		TotalCarryCost: "0", InitialRiskAmount: "5", EntryAt: start,
		ExitAt: start.Add(time.Hour), ExitReason: "take_profit", GrossPnL: "10", NetPnL: "10",
	}
	simulation := backtest.PortfolioSimulationResult{
		RunID: manifest.RunID, DatasetFingerprint: input.Dataset.Fingerprint,
		TradingCosts: input.TradingCosts, CarryCosts: input.CarryCosts,
		Trades: []backtest.TradeRecord{trade}, Equity: []backtest.PortfolioEquityPoint{},
		CarryRecords: []backtest.PortfolioCarryRecord{}, Rejections: []backtest.PortfolioOrderRejection{},
	}
	policy := domainexperiment.MarketRegimePolicy{
		Version: domainexperiment.MarketRegimePolicyVersion, LookbackBars: 3, MinimumBars: 3, BarIntervalSeconds: 3600,
		TrendThresholdPercent: "1", LowVolatilityMaximumPct: "2", HighVolatilityMinimumPct: "3",
		LowLiquidityMaximumQuote: "500", HighLiquidityMinimumQuote: "1000",
	}
	observations := []domainexperiment.MarketRegimeObservation{
		{ClosedAt: start.Add(-2 * time.Hour), High: "101", Low: "99", Close: "100", QuoteVolume: "1000"},
		{ClosedAt: start.Add(-time.Hour), High: "102", Low: "100", Close: "101", QuoteVolume: "1200"},
		{ClosedAt: start, High: "103", Low: "101", Close: "102", QuoteVolume: "1400"},
	}
	classification, err := domainexperiment.BuildMarketRegime(strings.Repeat("c", 64), start, observations, policy)
	if err != nil {
		t.Fatal(err)
	}
	artifact, err := domainexperiment.BuildMarketRegimeArtifact("binance_spot", "BTCUSDT", "1h", classification)
	if err != nil {
		t.Fatal(err)
	}
	return manifest, simulation, artifact
}

func TestMarketRegimePerformanceReportServiceAssemblesFromVerifiedSources(t *testing.T) {
	manifest, simulation, artifact := marketRegimeReportServiceFixture(t)
	results := &marketRegimeReportResultStub{simulation: simulation, fingerprint: strings.Repeat("b", 64)}
	artifacts := &marketRegimeReportArtifactStub{artifacts: []domainexperiment.MarketRegimeArtifact{artifact}}
	service, err := NewMarketRegimePerformanceReportService(marketRegimeReportRunStub{manifest: manifest}, results, artifacts)
	if err != nil {
		t.Fatal(err)
	}
	report, err := service.Get(context.Background(), manifest.RunID, artifact.PolicyFingerprint)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if err := report.Validate(); err != nil {
		t.Fatalf("report Validate: %v", err)
	}
	if report.Coverage.ClassifiedTradeCount != 1 || results.calls != 1 || artifacts.calls != 1 {
		t.Fatalf("unexpected report/source calls: coverage=%+v results=%d artifacts=%d", report.Coverage, results.calls, artifacts.calls)
	}
}

func TestMarketRegimePerformanceReportServiceRejectsUnfinishedRun(t *testing.T) {
	manifest, simulation, artifact := marketRegimeReportServiceFixture(t)
	manifest.Status = backtest.BacktestRunRunning
	results := &marketRegimeReportResultStub{simulation: simulation, fingerprint: strings.Repeat("b", 64)}
	artifacts := &marketRegimeReportArtifactStub{artifacts: []domainexperiment.MarketRegimeArtifact{artifact}}
	service, err := NewMarketRegimePerformanceReportService(marketRegimeReportRunStub{manifest: manifest}, results, artifacts)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.Get(context.Background(), manifest.RunID, artifact.PolicyFingerprint); err == nil {
		t.Fatal("unfinished run was accepted")
	}
	if results.calls != 0 || artifacts.calls != 0 {
		t.Fatalf("sources were read for unfinished run: results=%d artifacts=%d", results.calls, artifacts.calls)
	}
}
