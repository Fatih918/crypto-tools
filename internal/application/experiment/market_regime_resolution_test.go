package experiment

import (
	"context"
	"errors"
	"testing"
	"time"

	domainexperiment "github.com/Fatih918/crypto-tools/internal/experiment"
	"github.com/Fatih918/crypto-tools/internal/marketdata"
)

type marketRegimeCandleReaderStub struct {
	candles []marketdata.Candle
	query   marketdata.CandleQuery
	err     error
}

func (s *marketRegimeCandleReaderStub) ListCandles(_ context.Context, query marketdata.CandleQuery) ([]marketdata.Candle, error) {
	s.query = query
	return s.candles, s.err
}

func marketRegimeResolutionFixture() (MarketRegimeResolutionRequest, []marketdata.Candle) {
	from := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	request := MarketRegimeResolutionRequest{
		ProviderID: "binance", InstrumentID: "instrument-1", Timeframe: "1h",
		From: from, To: from.Add(3 * time.Hour), EvaluatedAt: from.Add(3 * time.Hour),
		Policy: domainexperiment.MarketRegimePolicy{
			Version: domainexperiment.MarketRegimePolicyVersion, LookbackBars: 3, MinimumBars: 3, BarIntervalSeconds: 3600,
			TrendThresholdPercent: "1", LowVolatilityMaximumPct: "2", HighVolatilityMinimumPct: "3",
			LowLiquidityMaximumQuote: "500", HighLiquidityMinimumQuote: "1000",
		},
	}
	candles := []marketdata.Candle{
		{ID: "1", ProviderID: "binance", InstrumentID: "instrument-1", Timeframe: "1h", IntervalSeconds: 3600, OpenTime: from, Open: "99", High: "101", Low: "99", Close: "100", Volume: "10", QuoteVolume: marketRegimeStringPointer("1000"), IsFinal: true, QualityStatus: "valid"},
		{ID: "2", ProviderID: "binance", InstrumentID: "instrument-1", Timeframe: "1h", IntervalSeconds: 3600, OpenTime: from.Add(time.Hour), Open: "100", High: "102", Low: "100", Close: "101", Volume: "10", QuoteVolume: marketRegimeStringPointer("1200"), IsFinal: true, QualityStatus: "valid"},
		{ID: "3", ProviderID: "binance", InstrumentID: "instrument-1", Timeframe: "1h", IntervalSeconds: 3600, OpenTime: from.Add(2 * time.Hour), Open: "101", High: "103", Low: "101", Close: "102", Volume: "10", QuoteVolume: marketRegimeStringPointer("1400"), IsFinal: true, QualityStatus: "valid"},
	}
	return request, candles
}

func marketRegimeStringPointer(value string) *string { return &value }

func TestResolveMarketRegimeUsesFinalProviderScopedCompleteWindow(t *testing.T) {
	request, candles := marketRegimeResolutionFixture()
	reader := &marketRegimeCandleReaderStub{candles: candles}
	got, err := ResolveMarketRegime(context.Background(), reader, request)
	if err != nil {
		t.Fatalf("ResolveMarketRegime() error = %v", err)
	}
	if got.DatasetFingerprint == "" || got.Classification.DatasetFingerprint != got.DatasetFingerprint ||
		got.Classification.Status != domainexperiment.MarketRegimeSufficient || got.Classification.Trend != domainexperiment.MarketRegimeUp {
		t.Fatalf("unexpected resolution: %+v", got)
	}
	if reader.query.ProviderID != request.ProviderID || reader.query.InstrumentID != request.InstrumentID ||
		reader.query.Timeframe != request.Timeframe || !reader.query.FinalOnly || reader.query.Limit != request.Policy.LookbackBars {
		t.Fatalf("resolver did not issue a bounded final-only scoped query: %+v", reader.query)
	}
	replay, err := ResolveMarketRegime(context.Background(), reader, request)
	if err != nil || replay.DatasetFingerprint != got.DatasetFingerprint {
		t.Fatalf("resolution fingerprint is not deterministic: replay=%+v err=%v", replay, err)
	}
}

func TestResolveMarketRegimeRejectsIncompleteOrUntrustedCandles(t *testing.T) {
	request, candles := marketRegimeResolutionFixture()
	tests := []struct {
		name   string
		mutate func([]marketdata.Candle) []marketdata.Candle
	}{
		{"missing candle", func(v []marketdata.Candle) []marketdata.Candle { return v[:2] }},
		{"foreign provider", func(v []marketdata.Candle) []marketdata.Candle { v[1].ProviderID = "other"; return v }},
		{"provisional candle", func(v []marketdata.Candle) []marketdata.Candle { v[1].IsFinal = false; return v }},
		{"suspect candle", func(v []marketdata.Candle) []marketdata.Candle { v[1].QualityStatus = "suspect"; return v }},
		{"missing quote volume", func(v []marketdata.Candle) []marketdata.Candle { v[1].QuoteVolume = nil; return v }},
		{"timestamp gap", func(v []marketdata.Candle) []marketdata.Candle {
			v[1].OpenTime = v[1].OpenTime.Add(time.Minute)
			return v
		}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			copyCandles := append([]marketdata.Candle(nil), candles...)
			reader := &marketRegimeCandleReaderStub{candles: test.mutate(copyCandles)}
			if _, err := ResolveMarketRegime(context.Background(), reader, request); err == nil {
				t.Fatal("expected fail-closed resolution error")
			}
		})
	}
}

func TestResolveMarketRegimePropagatesReaderFailure(t *testing.T) {
	request, _ := marketRegimeResolutionFixture()
	reader := &marketRegimeCandleReaderStub{err: errors.New("database unavailable")}
	if _, err := ResolveMarketRegime(context.Background(), reader, request); err == nil {
		t.Fatal("expected persisted market-data error")
	}
}

func TestResolveMarketRegimeRejectsWindowAfterEvaluation(t *testing.T) {
	request, candles := marketRegimeResolutionFixture()
	request.EvaluatedAt = request.EvaluatedAt.Add(-time.Second)
	reader := &marketRegimeCandleReaderStub{candles: candles}
	if _, err := ResolveMarketRegime(context.Background(), reader, request); err == nil {
		t.Fatal("expected future-window rejection")
	}
}
