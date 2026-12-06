package intelligence

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

const MaxLiquidityWindowIntervals int64 = 10000

var ErrInvalidLiquidityWindow = errors.New("invalid liquidity observation window")

// LiquidityCandle is the minimal, provider-neutral candle projection required
// by liquidity analysis. Decimal quantities remain strings to avoid float loss.
type LiquidityCandle struct {
	OpenTime      time.Time
	QuoteVolume   *string
	TradeCount    *int64
	IsFinal       bool
	QualityStatus string
}

// LiquidityWindow describes one provider/instrument/timeframe observation over
// a half-open UTC interval [From, To). The window must be bounded and aligned
// to fixed candle intervals before it can be analyzed.
type LiquidityWindow struct {
	ProviderID      string
	InstrumentID    string
	Timeframe       string
	IntervalSeconds int64
	From            time.Time
	To              time.Time
	Provenance      SourceProvenance
	Candles         []LiquidityCandle
}

func (w LiquidityWindow) ExpectedIntervals() (int64, error) {
	if err := w.validateBounds(); err != nil {
		return 0, err
	}
	return (w.To.Unix() - w.From.Unix()) / w.IntervalSeconds, nil
}

// Validate enforces the data boundary, not liquidity quality or a risk verdict.
// Suspect candles remain visible to downstream policy; rejected and provisional
// candles are not accepted as historical observations.
func (w LiquidityWindow) Validate() error {
	if err := w.validateBounds(); err != nil {
		return err
	}
	if strings.TrimSpace(w.ProviderID) == "" || strings.TrimSpace(w.InstrumentID) == "" || strings.TrimSpace(w.Timeframe) == "" {
		return fmt.Errorf("%w: provider, instrument, and timeframe are required", ErrInvalidLiquidityWindow)
	}
	if err := w.Provenance.Validate(); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidLiquidityWindow, err)
	}

	var previous time.Time
	for index, candle := range w.Candles {
		if candle.OpenTime.IsZero() || candle.OpenTime.Nanosecond() != 0 {
			return fmt.Errorf("%w: candle %d has an invalid open timestamp", ErrInvalidLiquidityWindow, index)
		}
		if candle.OpenTime.Before(w.From) || !candle.OpenTime.Before(w.To) {
			return fmt.Errorf("%w: candle %d is outside the requested half-open window", ErrInvalidLiquidityWindow, index)
		}
		if candle.OpenTime.Unix()%w.IntervalSeconds != 0 {
			return fmt.Errorf("%w: candle %d is not aligned to the UTC interval", ErrInvalidLiquidityWindow, index)
		}
		if index > 0 && !candle.OpenTime.After(previous) {
			return fmt.Errorf("%w: candles must be strictly ordered without duplicates", ErrInvalidLiquidityWindow)
		}
		if !candle.IsFinal {
			return fmt.Errorf("%w: candle %d is provisional", ErrInvalidLiquidityWindow, index)
		}
		if candle.QualityStatus != "valid" && candle.QualityStatus != "suspect" {
			return fmt.Errorf("%w: candle %d has unsupported quality status %q", ErrInvalidLiquidityWindow, index, candle.QualityStatus)
		}
		if candle.QuoteVolume != nil && strings.TrimSpace(*candle.QuoteVolume) == "" {
			return fmt.Errorf("%w: candle %d has an empty quote volume", ErrInvalidLiquidityWindow, index)
		}
		if candle.TradeCount != nil && *candle.TradeCount < 0 {
			return fmt.Errorf("%w: candle %d has a negative trade count", ErrInvalidLiquidityWindow, index)
		}
		previous = candle.OpenTime
	}
	return nil
}

func (w LiquidityWindow) validateBounds() error {
	if w.IntervalSeconds < 1 {
		return fmt.Errorf("%w: interval seconds must be positive", ErrInvalidLiquidityWindow)
	}
	if w.From.IsZero() || w.To.IsZero() || !w.To.After(w.From) {
		return fmt.Errorf("%w: a valid half-open time range is required", ErrInvalidLiquidityWindow)
	}
	if w.From.Nanosecond() != 0 || w.To.Nanosecond() != 0 ||
		w.From.UTC().Unix()%w.IntervalSeconds != 0 || w.To.UTC().Unix()%w.IntervalSeconds != 0 {
		return fmt.Errorf("%w: window bounds must align to UTC interval boundaries", ErrInvalidLiquidityWindow)
	}
	span := w.To.UTC().Unix() - w.From.UTC().Unix()
	if span%w.IntervalSeconds != 0 {
		return fmt.Errorf("%w: window duration must be divisible by the candle interval", ErrInvalidLiquidityWindow)
	}
	if span/w.IntervalSeconds > MaxLiquidityWindowIntervals {
		return fmt.Errorf("%w: window exceeds %d intervals", ErrInvalidLiquidityWindow, MaxLiquidityWindowIntervals)
	}
	return nil
}
