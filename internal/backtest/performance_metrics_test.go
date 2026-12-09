package backtest

import (
	"strings"
	"testing"
	"time"
)

func performanceTime(hour int) time.Time {
	return time.Date(2026, 1, 1, hour, 0, 0, 0, time.UTC)
}

func performanceTrade(id string, entry, exit time.Time, gross, net string) TradeRecord {
	return TradeRecord{
		TradeID: id, RunID: "run-performance", InstrumentID: id, Timeframe: "1h",
		Side: OutcomeSideLong, Quantity: "1", EntryPrice: "100", ExitPrice: "110",
		ExecutedEntryPrice: "100", ExecutedExitPrice: "110",
		EntryFee: "0", ExitFee: "0", EntrySpreadCost: "0", ExitSpreadCost: "0",
		EntrySlippageCost: "0", ExitSlippageCost: "0", TotalTradingCost: "0",
		TotalCarryCost: "0", InitialRiskAmount: "10", EntryAt: entry, ExitAt: exit,
		ExitReason: "take_profit", GrossPnL: gross, NetPnL: net,
	}
}

func performanceSimulation(trades []TradeRecord, equity []PortfolioEquityPoint) PortfolioSimulationResult {
	return PortfolioSimulationResult{
		RunID: "run-performance", TradingCosts: DefaultTradingCostPolicy(),
		CarryCosts: DefaultCarryCostPolicy(), CarryRecords: []PortfolioCarryRecord{},
		Trades: trades, Equity: equity, Rejections: []PortfolioOrderRejection{},
	}
}

func TestCalculatePerformanceMetricsTradeEquityExposureAndBenchmark(t *testing.T) {
	request := PerformanceMetricsRequest{
		Policy: DefaultPerformancePolicy(), InitialEquity: "1000",
		EvaluationStart: performanceTime(10), EvaluationEnd: performanceTime(14),
		Simulation: performanceSimulation(
			[]TradeRecord{
				performanceTrade("trade-win", performanceTime(10), performanceTime(12), "20", "20"),
				performanceTrade("trade-loss", performanceTime(11), performanceTime(13), "-10", "-10"),
			},
			[]PortfolioEquityPoint{
				{At: performanceTime(10), Cash: "1000", Equity: "1000"},
				{At: performanceTime(12), Cash: "900", Equity: "900"},
				{At: performanceTime(14), Cash: "1100", Equity: "1100"},
			},
		),
		Benchmark: []BenchmarkEquityPoint{
			{At: performanceTime(10), Equity: "100"},
			{At: performanceTime(14), Equity: "105"},
		},
	}
	got, err := CalculatePerformanceMetrics(request)
	if err != nil {
		t.Fatalf("calculate metrics: %v", err)
	}
	if got.TradeCount != 2 || got.WinCount != 1 || got.LossCount != 1 || got.BreakevenCount != 0 {
		t.Fatalf("unexpected classification: %+v", got)
	}
	if got.WinRatePercent != "50" || got.LossRatePercent != "50" || got.BreakevenRatePercent != "0" {
		t.Fatalf("unexpected rates: %+v", got)
	}
	if got.NetExpectancyPerTrade != "5" || got.AverageRealizedR != "0.5" ||
		got.ProfitFactor != "2" || got.AverageWin != "20" || got.AverageLoss != "10" {
		t.Fatalf("unexpected trade metrics: %+v", got)
	}
	if got.TotalReturnPercent != "10" || got.MaxDrawdownAbsolute != "100" ||
		got.MaxDrawdownPercent != "10" || got.MaxDrawdownDurationSeconds != 14400 {
		t.Fatalf("unexpected equity metrics: %+v", got)
	}
	if got.TimeInMarketSeconds != 10800 || got.ExposurePercent != "75" {
		t.Fatalf("overlapping trade intervals should be unioned: %+v", got)
	}
	if got.BenchmarkStatus != MetricAvailable || got.BenchmarkReturnPercent != "5" ||
		got.ExcessReturnPercent != "5" {
		t.Fatalf("unexpected benchmark metrics: %+v", got)
	}
}

func TestCalculatePerformanceMetricsNoTradesAndNoBenchmark(t *testing.T) {
	request := PerformanceMetricsRequest{
		Policy: DefaultPerformancePolicy(), InitialEquity: "100",
		EvaluationStart: performanceTime(1), EvaluationEnd: performanceTime(3),
		Simulation: performanceSimulation(nil, []PortfolioEquityPoint{
			{At: performanceTime(1), Cash: "100", Equity: "100"},
			{At: performanceTime(3), Cash: "100", Equity: "100"},
		}),
	}
	got, err := CalculatePerformanceMetrics(request)
	if err != nil {
		t.Fatalf("calculate empty metrics: %v", err)
	}
	if got.TradeMetricsStatus != MetricUnavailable || got.ProfitFactorStatus != MetricUnavailable {
		t.Fatalf("trade metrics must be unavailable without trades: %+v", got)
	}
	if got.TimeInMarketSeconds != 0 || got.ExposurePercent != "0" ||
		got.MaxDrawdownAbsolute != "0" || got.MaxDrawdownPercent != "0" ||
		got.BenchmarkStatus != MetricUnavailable {
		t.Fatalf("unexpected empty metrics: %+v", got)
	}
}

func TestCalculatePerformanceMetricsProfitFactorUndefinedWithoutLosses(t *testing.T) {
	request := PerformanceMetricsRequest{
		Policy: DefaultPerformancePolicy(), InitialEquity: "100",
		EvaluationStart: performanceTime(1), EvaluationEnd: performanceTime(3),
		Simulation: performanceSimulation(
			[]TradeRecord{performanceTrade("winner", performanceTime(1), performanceTime(2), "10", "10")},
			[]PortfolioEquityPoint{{At: performanceTime(1), Cash: "100", Equity: "100"}, {At: performanceTime(3), Cash: "110", Equity: "110"}},
		),
	}
	got, err := CalculatePerformanceMetrics(request)
	if err != nil {
		t.Fatalf("calculate metrics: %v", err)
	}
	if got.ProfitFactorStatus != MetricUndefined || got.ProfitFactor != "" {
		t.Fatalf("profit factor must be undefined, not infinity: %+v", got)
	}
}

func TestCalculatePerformanceMetricsRejectsInvalidBenchmarkAlignment(t *testing.T) {
	request := PerformanceMetricsRequest{
		Policy: DefaultPerformancePolicy(), InitialEquity: "100",
		EvaluationStart: performanceTime(1), EvaluationEnd: performanceTime(3),
		Simulation: performanceSimulation(nil, []PortfolioEquityPoint{{At: performanceTime(1), Cash: "100", Equity: "100"}}),
		Benchmark:  []BenchmarkEquityPoint{{At: performanceTime(1), Equity: "100"}, {At: performanceTime(2), Equity: "101"}},
	}
	_, err := CalculatePerformanceMetrics(request)
	if err == nil || !strings.Contains(err.Error(), "exact evaluation start and end") {
		t.Fatalf("expected benchmark alignment error, got %v", err)
	}
}

func TestCalculatePerformanceMetricsRejectsNonPositiveEquity(t *testing.T) {
	request := PerformanceMetricsRequest{
		Policy: DefaultPerformancePolicy(), InitialEquity: "100",
		EvaluationStart: performanceTime(1), EvaluationEnd: performanceTime(3),
		Simulation: performanceSimulation(nil, []PortfolioEquityPoint{
			{At: performanceTime(1), Cash: "100", Equity: "100"},
			{At: performanceTime(2), Cash: "0", Equity: "0"},
		}),
	}
	if _, err := CalculatePerformanceMetrics(request); err == nil {
		t.Fatal("expected non-positive equity to be rejected")
	}
}
