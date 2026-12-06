package intelligenceapp

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/Fatih918/crypto-tools/internal/intelligence"
	"github.com/Fatih918/crypto-tools/internal/marketdata"
)

var (
	ErrInvalidLiquidityWindowRequest = errors.New("invalid liquidity window request")
	ErrLiquidityWindowTooLarge       = errors.New("liquidity window exceeds repository query limit")
)

// LiquidityCandleReader is the read-only boundary to persisted provider candles.
type LiquidityCandleReader interface {
	ListCandles(context.Context, marketdata.CandleQuery) ([]marketdata.Candle, error)
}

// LiquidityWindowRequest selects one provider-scoped market-data window. Provenance
// is explicit because the market-data repository does not infer source observation
// timestamps from local ingestion timestamps.
type LiquidityWindowRequest struct {
	ProviderID      string
	InstrumentID    string
	Timeframe       string
	IntervalSeconds int64
	From            time.Time
	To              time.Time
	Provenance      intelligence.SourceProvenance
}

// LiquidityWindowService projects persisted final candles into the intelligence
// domain contract. It does not fetch providers, calculate scores, or persist results.
type LiquidityWindowService struct {
	candles LiquidityCandleReader
}

func NewLiquidityWindowService(candles LiquidityCandleReader) (*LiquidityWindowService, error) {
	if candles == nil {
		return nil, errors.New("liquidity candle reader is required")
	}
	return &LiquidityWindowService{candles: candles}, nil
}

// LoadWindow reads at most 1,000 expected intervals from one provider and maps
// final, non-rejected candles without imputing absent intervals or nullable fields.
func (s *LiquidityWindowService) LoadWindow(ctx context.Context, request LiquidityWindowRequest) (intelligence.LiquidityWindow, error) {
	if s == nil || s.candles == nil {
		return intelligence.LiquidityWindow{}, errors.New("liquidity window service is not initialized")
	}
	if ctx == nil {
		return intelligence.LiquidityWindow{}, fmt.Errorf("%w: context is required", ErrInvalidLiquidityWindowRequest)
	}
	if err := ctx.Err(); err != nil {
		return intelligence.LiquidityWindow{}, err
	}

	window := intelligence.LiquidityWindow{
		ProviderID: request.ProviderID, InstrumentID: request.InstrumentID,
		Timeframe: request.Timeframe, IntervalSeconds: request.IntervalSeconds,
		From: request.From.UTC(), To: request.To.UTC(), Provenance: request.Provenance,
	}
	if err := window.Validate(); err != nil {
		return intelligence.LiquidityWindow{}, fmt.Errorf("%w: %v", ErrInvalidLiquidityWindowRequest, err)
	}
	expected, err := window.ExpectedIntervals()
	if err != nil {
		return intelligence.LiquidityWindow{}, fmt.Errorf("%w: %v", ErrInvalidLiquidityWindowRequest, err)
	}
	if expected > marketdata.MaxCandleQueryLimit {
		return intelligence.LiquidityWindow{}, fmt.Errorf("%w: requested %d intervals; maximum is %d", ErrLiquidityWindowTooLarge, expected, marketdata.MaxCandleQueryLimit)
	}

	query := marketdata.CandleQuery{
		ProviderID: request.ProviderID, InstrumentID: request.InstrumentID,
		Timeframe: request.Timeframe, From: request.From.UTC(), To: request.To.UTC(),
		Limit: int(expected), FinalOnly: true,
	}
	persisted, err := s.candles.ListCandles(ctx, query)
	if err != nil {
		return intelligence.LiquidityWindow{}, fmt.Errorf("load persisted liquidity candles: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return intelligence.LiquidityWindow{}, err
	}

	window.Candles = make([]intelligence.LiquidityCandle, 0, len(persisted))
	for index, candle := range persisted {
		if candle.ProviderID != request.ProviderID || candle.InstrumentID != request.InstrumentID ||
			candle.Timeframe != request.Timeframe || candle.IntervalSeconds != request.IntervalSeconds {
			return intelligence.LiquidityWindow{}, fmt.Errorf("%w: persisted candle %d identity or interval does not match request", ErrInvalidLiquidityWindowRequest, index)
		}
		if !candle.IsFinal {
			return intelligence.LiquidityWindow{}, fmt.Errorf("%w: repository returned provisional candle %d despite final-only query", ErrInvalidLiquidityWindowRequest, index)
		}
		window.Candles = append(window.Candles, intelligence.LiquidityCandle{
			OpenTime: candle.OpenTime.UTC(), QuoteVolume: cloneString(candle.QuoteVolume),
			TradeCount: cloneInt64(candle.TradeCount), IsFinal: candle.IsFinal,
			QualityStatus: candle.QualityStatus,
		})
	}
	if err := window.Validate(); err != nil {
		return intelligence.LiquidityWindow{}, fmt.Errorf("%w: persisted observations: %v", ErrInvalidLiquidityWindowRequest, err)
	}
	return window, nil
}

func cloneString(value *string) *string {
	if value == nil {
		return nil
	}
	copy := *value
	return &copy
}

func cloneInt64(value *int64) *int64 {
	if value == nil {
		return nil
	}
	copy := *value
	return &copy
}
