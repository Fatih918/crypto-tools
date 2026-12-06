package intelligence

import (
	"testing"
	"time"
)

func validLiquidityWindow() LiquidityWindow {
	from := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	observed := from.Add(2 * time.Hour)
	quoteVolume := "1234.567"
	trades := int64(42)
	return LiquidityWindow{
		ProviderID: "binance_spot", InstrumentID: "instrument-1", Timeframe: "1h",
		IntervalSeconds: 3600, From: from, To: from.Add(2 * time.Hour),
		Provenance: SourceProvenance{
			SourceID: "binance_spot", Reference: "BTCUSDT:1h:2026-12-01T00:00:00Z",
			ObservedAt: observed, RetrievedAt: observed.Add(time.Second),
		},
		Candles: []LiquidityCandle{
			{OpenTime: from, QuoteVolume: &quoteVolume, TradeCount: &trades, IsFinal: true, QualityStatus: "valid"},
			{OpenTime: from.Add(time.Hour), QuoteVolume: nil, TradeCount: &trades, IsFinal: true, QualityStatus: "suspect"},
		},
	}
}

func TestLiquidityWindowValidate(t *testing.T) {
	if err := validLiquidityWindow().Validate(); err != nil {
		t.Fatalf("Validate() error = %v", err)
	}
}

func TestLiquidityWindowExpectedIntervals(t *testing.T) {
	got, err := validLiquidityWindow().ExpectedIntervals()
	if err != nil {
		t.Fatalf("ExpectedIntervals() error = %v", err)
	}
	if got != 2 {
		t.Fatalf("ExpectedIntervals() = %d, want 2", got)
	}
}

func TestLiquidityWindowRejectsInvalidBounds(t *testing.T) {
	tests := []struct {
		name string
		edit func(*LiquidityWindow)
	}{
		{name: "empty range", edit: func(w *LiquidityWindow) { w.To = w.From }},
		{name: "unaligned start", edit: func(w *LiquidityWindow) { w.From = w.From.Add(time.Minute) }},
		{name: "unaligned duration", edit: func(w *LiquidityWindow) { w.To = w.To.Add(time.Minute) }},
		{name: "too many intervals", edit: func(w *LiquidityWindow) { w.To = w.From.Add(time.Duration(MaxLiquidityWindowIntervals+1) * time.Hour) }},
		{name: "invalid interval", edit: func(w *LiquidityWindow) { w.IntervalSeconds = 0 }},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			window := validLiquidityWindow()
			test.edit(&window)
			if err := window.Validate(); err == nil {
				t.Fatal("Validate() error = nil, want invalid bounds")
			}
		})
	}
}

func TestLiquidityWindowRejectsInvalidCandleObservations(t *testing.T) {
	tests := []struct {
		name string
		edit func(*LiquidityWindow)
	}{
		{name: "outside window", edit: func(w *LiquidityWindow) { w.Candles[0].OpenTime = w.To }},
		{name: "duplicate timestamp", edit: func(w *LiquidityWindow) { w.Candles[1].OpenTime = w.Candles[0].OpenTime }},
		{name: "provisional candle", edit: func(w *LiquidityWindow) { w.Candles[0].IsFinal = false }},
		{name: "rejected candle", edit: func(w *LiquidityWindow) { w.Candles[0].QualityStatus = "rejected" }},
		{name: "unknown quality", edit: func(w *LiquidityWindow) { w.Candles[0].QualityStatus = "unknown" }},
		{name: "empty quote volume", edit: func(w *LiquidityWindow) { empty := " "; w.Candles[0].QuoteVolume = &empty }},
		{name: "negative trade count", edit: func(w *LiquidityWindow) { negative := int64(-1); w.Candles[0].TradeCount = &negative }},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			window := validLiquidityWindow()
			test.edit(&window)
			if err := window.Validate(); err == nil {
				t.Fatal("Validate() error = nil, want invalid candle")
			}
		})
	}
}

func TestLiquidityWindowRequiresValidProvenance(t *testing.T) {
	window := validLiquidityWindow()
	window.Provenance.RetrievedAt = window.Provenance.ObservedAt.Add(-time.Second)
	if err := window.Validate(); err == nil {
		t.Fatal("Validate() error = nil, want invalid provenance chronology")
	}
}
