package intelligenceapp

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Fatih918/crypto-tools/internal/intelligence"
	"github.com/Fatih918/crypto-tools/internal/marketdata"
)

type liquidityCandleReaderFunc func(context.Context, marketdata.CandleQuery) ([]marketdata.Candle, error)

func (f liquidityCandleReaderFunc) ListCandles(ctx context.Context, query marketdata.CandleQuery) ([]marketdata.Candle, error) {
	return f(ctx, query)
}

func TestLiquidityWindowServiceLoadsFinalProviderScopedCandles(t *testing.T) {
	start := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	quote := "1250.5000"
	trades := int64(42)
	candles := []marketdata.Candle{
		liquidityCandle("provider-a", "instrument-a", "1m", start, &quote, &trades, "valid"),
		liquidityCandle("provider-a", "instrument-a", "1m", start.Add(time.Minute), nil, nil, "suspect"),
	}
	service, err := NewLiquidityWindowService(liquidityCandleReaderFunc(func(_ context.Context, query marketdata.CandleQuery) ([]marketdata.Candle, error) {
		if query.ProviderID != "provider-a" || query.InstrumentID != "instrument-a" || query.Timeframe != "1m" {
			t.Fatalf("unexpected query identity: %+v", query)
		}
		if !query.From.Equal(start) || !query.To.Equal(start.Add(2*time.Minute)) || query.Limit != 2 || !query.FinalOnly {
			t.Fatalf("unexpected query bounds: %+v", query)
		}
		return candles, nil
	}))
	if err != nil {
		t.Fatalf("create service: %v", err)
	}

	window, err := service.LoadWindow(context.Background(), validLiquidityWindowRequest(start, start.Add(2*time.Minute)))
	if err != nil {
		t.Fatalf("LoadWindow(): %v", err)
	}
	if len(window.Candles) != 2 || window.Candles[0].QuoteVolume == nil || *window.Candles[0].QuoteVolume != quote ||
		window.Candles[0].TradeCount == nil || *window.Candles[0].TradeCount != trades ||
		window.Candles[1].QualityStatus != "suspect" || window.Candles[1].QuoteVolume != nil {
		t.Fatalf("unexpected projected liquidity window: %+v", window.Candles)
	}
	// The projection must not alias mutable repository values.
	*window.Candles[0].QuoteVolume = "mutated"
	if quote != "1250.5000" {
		t.Fatal("projected quote volume aliases repository memory")
	}
}

func TestLiquidityWindowServicePreservesMissingIntervals(t *testing.T) {
	start := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	service, err := NewLiquidityWindowService(liquidityCandleReaderFunc(func(context.Context, marketdata.CandleQuery) ([]marketdata.Candle, error) {
		return []marketdata.Candle{
			liquidityCandle("provider-a", "instrument-a", "1m", start, nil, nil, "valid"),
			liquidityCandle("provider-a", "instrument-a", "1m", start.Add(2*time.Minute), nil, nil, "valid"),
		}, nil
	}))
	if err != nil {
		t.Fatalf("create service: %v", err)
	}
	window, err := service.LoadWindow(context.Background(), validLiquidityWindowRequest(start, start.Add(3*time.Minute)))
	if err != nil {
		t.Fatalf("LoadWindow(): %v", err)
	}
	metrics, err := intelligence.CalculateLiquidityMetrics(window)
	if err != nil {
		t.Fatalf("calculate metrics: %v", err)
	}
	if metrics.ExpectedIntervals != 3 || metrics.ObservedIntervals != 2 || metrics.MissingIntervals != 1 ||
		metrics.QuoteTurnoverComplete || metrics.TradeCountComplete {
		t.Fatalf("missing interval was not preserved: %+v", metrics)
	}
}

func TestLiquidityWindowServiceRejectsRepositoryContractViolations(t *testing.T) {
	start := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	tests := []struct {
		name   string
		candle marketdata.Candle
	}{
		{name: "wrong provider", candle: liquidityCandle("provider-b", "instrument-a", "1m", start, nil, nil, "valid")},
		{name: "wrong instrument", candle: liquidityCandle("provider-a", "instrument-b", "1m", start, nil, nil, "valid")},
		{name: "wrong timeframe", candle: liquidityCandle("provider-a", "instrument-a", "5m", start, nil, nil, "valid")},
		{name: "wrong interval", candle: func() marketdata.Candle {
			c := liquidityCandle("provider-a", "instrument-a", "1m", start, nil, nil, "valid")
			c.IntervalSeconds = 300
			return c
		}()},
		{name: "provisional", candle: func() marketdata.Candle {
			c := liquidityCandle("provider-a", "instrument-a", "1m", start, nil, nil, "valid")
			c.IsFinal = false
			return c
		}()},
		{name: "rejected quality", candle: liquidityCandle("provider-a", "instrument-a", "1m", start, nil, nil, "rejected")},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			service, err := NewLiquidityWindowService(liquidityCandleReaderFunc(func(context.Context, marketdata.CandleQuery) ([]marketdata.Candle, error) {
				return []marketdata.Candle{test.candle}, nil
			}))
			if err != nil {
				t.Fatalf("create service: %v", err)
			}
			_, err = service.LoadWindow(context.Background(), validLiquidityWindowRequest(start, start.Add(time.Minute)))
			if !errors.Is(err, ErrInvalidLiquidityWindowRequest) {
				t.Fatalf("LoadWindow() error = %v, want ErrInvalidLiquidityWindowRequest", err)
			}
		})
	}
}

func TestLiquidityWindowServiceRejectsInvalidAndOversizedRequestsBeforeQuery(t *testing.T) {
	start := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	called := false
	service, err := NewLiquidityWindowService(liquidityCandleReaderFunc(func(context.Context, marketdata.CandleQuery) ([]marketdata.Candle, error) {
		called = true
		return nil, nil
	}))
	if err != nil {
		t.Fatalf("create service: %v", err)
	}
	invalid := validLiquidityWindowRequest(start, start.Add(time.Minute))
	invalid.Provenance.Reference = ""
	if _, err := service.LoadWindow(context.Background(), invalid); !errors.Is(err, ErrInvalidLiquidityWindowRequest) {
		t.Fatalf("invalid request error = %v", err)
	}
	oversized := validLiquidityWindowRequest(start, start.Add(1001*time.Minute))
	if _, err := service.LoadWindow(context.Background(), oversized); !errors.Is(err, ErrLiquidityWindowTooLarge) {
		t.Fatalf("oversized request error = %v", err)
	}
	if called {
		t.Fatal("repository called for invalid or oversized request")
	}
}

func TestLiquidityWindowServicePropagatesReaderErrorAndContextCancellation(t *testing.T) {
	start := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	readerErr := errors.New("database unavailable")
	service, err := NewLiquidityWindowService(liquidityCandleReaderFunc(func(context.Context, marketdata.CandleQuery) ([]marketdata.Candle, error) {
		return nil, readerErr
	}))
	if err != nil {
		t.Fatalf("create service: %v", err)
	}
	if _, err := service.LoadWindow(context.Background(), validLiquidityWindowRequest(start, start.Add(time.Minute))); !errors.Is(err, readerErr) {
		t.Fatalf("reader error = %v, want wrapped reader error", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := service.LoadWindow(ctx, validLiquidityWindowRequest(start, start.Add(time.Minute))); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled context error = %v", err)
	}
}

func TestNewLiquidityWindowServiceRequiresReader(t *testing.T) {
	if _, err := NewLiquidityWindowService(nil); err == nil {
		t.Fatal("nil reader accepted")
	}
}

func validLiquidityWindowRequest(from, to time.Time) LiquidityWindowRequest {
	return LiquidityWindowRequest{
		ProviderID: "provider-a", InstrumentID: "instrument-a", Timeframe: "1m",
		IntervalSeconds: 60, From: from, To: to,
		Provenance: intelligence.SourceProvenance{
			SourceID: "provider-a", Reference: "market-data:provider-a:instrument-a:1m",
			ObservedAt: from, RetrievedAt: from.Add(10 * time.Minute),
		},
	}
}

func liquidityCandle(providerID, instrumentID, timeframe string, openTime time.Time, quoteVolume *string, tradeCount *int64, quality string) marketdata.Candle {
	return marketdata.Candle{
		ID: "candle-id", ProviderID: providerID, InstrumentID: instrumentID,
		Timeframe: timeframe, IntervalSeconds: 60, OpenTime: openTime,
		CloseTime: openTime.Add(time.Minute), IsFinal: true,
		QuoteVolume: quoteVolume, TradeCount: tradeCount, QualityStatus: quality,
	}
}
