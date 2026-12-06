package intelligence

import (
	"testing"
)

func TestCalculateLiquidityMetricsCompleteWindow(t *testing.T) {
	window := validLiquidityWindow()
	window.Candles[1].QualityStatus = "valid"
	quote := "2.500"
	window.Candles[1].QuoteVolume = &quote
	trades := int64(8)
	window.Candles[1].TradeCount = &trades

	got, err := CalculateLiquidityMetrics(window)
	if err != nil {
		t.Fatalf("CalculateLiquidityMetrics() error = %v", err)
	}
	if got.ExpectedIntervals != 2 || got.ObservedIntervals != 2 || got.MissingIntervals != 0 {
		t.Fatalf("unexpected interval coverage: %+v", got)
	}
	if got.ValidCandles != 2 || got.SuspectCandles != 0 {
		t.Fatalf("unexpected quality counts: %+v", got)
	}
	if !got.QuoteTurnoverComplete || got.QuoteTurnover != "1237.067" {
		t.Fatalf("quote turnover = %q complete=%v, want 1237.067 complete", got.QuoteTurnover, got.QuoteTurnoverComplete)
	}
	if !got.TradeCountComplete || got.TradeCountTotal != "50" {
		t.Fatalf("trade total = %q complete=%v, want 50 complete", got.TradeCountTotal, got.TradeCountComplete)
	}
}

func TestCalculateLiquidityMetricsMissingIntervalDoesNotEmitTotals(t *testing.T) {
	window := validLiquidityWindow()
	window.Candles = window.Candles[:1]

	got, err := CalculateLiquidityMetrics(window)
	if err != nil {
		t.Fatalf("CalculateLiquidityMetrics() error = %v", err)
	}
	if got.MissingIntervals != 1 || got.ObservedIntervals != 1 {
		t.Fatalf("unexpected interval coverage: %+v", got)
	}
	if got.QuoteTurnoverComplete || got.QuoteTurnover != "" {
		t.Fatalf("incomplete quote turnover must not be emitted: %+v", got)
	}
	if got.TradeCountComplete || got.TradeCountTotal != "" {
		t.Fatalf("incomplete trade total must not be emitted: %+v", got)
	}
}

func TestCalculateLiquidityMetricsMissingObservationDoesNotBecomeZero(t *testing.T) {
	window := validLiquidityWindow()
	window.Candles[1].QualityStatus = "valid"
	window.Candles[1].TradeCount = nil

	got, err := CalculateLiquidityMetrics(window)
	if err != nil {
		t.Fatalf("CalculateLiquidityMetrics() error = %v", err)
	}
	if got.QuoteTurnoverComplete || got.QuoteTurnover != "" {
		t.Fatalf("missing quote volume must make turnover incomplete: %+v", got)
	}
	if got.TradeCountComplete || got.TradeCountTotal != "" {
		t.Fatalf("missing trade count must make trade total incomplete: %+v", got)
	}
	if got.QuoteVolumeMissingCandles != 1 || got.TradeCountMissingCandles != 1 {
		t.Fatalf("missing observation counts not reported: %+v", got)
	}
}

func TestCalculateLiquidityMetricsSuspectCandlesExcludedFromTotals(t *testing.T) {
	window := validLiquidityWindow()
	got, err := CalculateLiquidityMetrics(window)
	if err != nil {
		t.Fatalf("CalculateLiquidityMetrics() error = %v", err)
	}
	if got.SuspectCandles != 1 || got.ValidCandles != 1 {
		t.Fatalf("quality counts = valid %d suspect %d", got.ValidCandles, got.SuspectCandles)
	}
	if got.QuoteTurnoverComplete || got.QuoteTurnover != "" || got.TradeCountComplete || got.TradeCountTotal != "" {
		t.Fatalf("suspect data must prevent complete totals: %+v", got)
	}
}

func TestCalculateLiquidityMetricsRejectsInvalidDecimal(t *testing.T) {
	window := validLiquidityWindow()
	invalid := "1e6"
	window.Candles[0].QuoteVolume = &invalid
	if _, err := CalculateLiquidityMetrics(window); err == nil {
		t.Fatal("CalculateLiquidityMetrics() error = nil, want invalid decimal")
	}
}

func TestCalculateLiquidityMetricsUsesArbitraryPrecision(t *testing.T) {
	window := validLiquidityWindow()
	window.Candles[1].QualityStatus = "valid"
	quote := "0.000000000000000001"
	window.Candles[1].QuoteVolume = &quote
	trades := int64(1)
	window.Candles[1].TradeCount = &trades
	window.Candles[0].QuoteVolume = stringPointer("999999999999999999999999.1")

	got, err := CalculateLiquidityMetrics(window)
	if err != nil {
		t.Fatalf("CalculateLiquidityMetrics() error = %v", err)
	}
	if got.QuoteTurnover != "999999999999999999999999.100000000000000001" {
		t.Fatalf("quote turnover = %q", got.QuoteTurnover)
	}
}

func stringPointer(value string) *string { return &value }
