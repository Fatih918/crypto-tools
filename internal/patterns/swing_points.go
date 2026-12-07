package patterns

import (
	"errors"
	"fmt"
	"math"
	"time"
)

// Candle is a finalized, quality-checked OHLC observation used by pattern
// recognition. Volume is intentionally excluded from geometric swing
// extraction.
type Candle struct {
	OpenTime      time.Time
	Open          float64
	High          float64
	Low           float64
	Close         float64
	IsFinal       bool
	QualityStatus string
}

type SwingType string

const (
	SwingHigh SwingType = "high"
	SwingLow  SwingType = "low"
)

// SwingPoint describes a strict local high or low. ConfirmedAtIndex and
// ConfirmedAt identify the first candle at which the right-side observation
// window is complete; they are not the pivot candle's timestamp.
type SwingPoint struct {
	Type              SwingType
	PivotIndex        int
	PivotTime         time.Time
	Price             float64
	ConfirmedAtIndex  int
	ConfirmedAt       time.Time
}

// ValidateCandles requires final, valid, contiguous OHLC observations. Gaps
// are rejected rather than bridged because doing so could create false pivots.
func ValidateCandles(candles []Candle, interval time.Duration) error {
	if len(candles) == 0 {
		return errors.New("at least one candle is required")
	}
	if interval <= 0 {
		return errors.New("candle interval must be positive")
	}

	for i, candle := range candles {
		if candle.OpenTime.IsZero() {
			return fmt.Errorf("candle %d: open time is required", i)
		}
		_, offset := candle.OpenTime.Zone()
		if offset != 0 {
			return fmt.Errorf("candle %d: open time must be UTC", i)
		}
		if !candle.IsFinal {
			return fmt.Errorf("candle %d: provisional candles are not accepted", i)
		}
		if candle.QualityStatus != "valid" {
			return fmt.Errorf("candle %d: quality status must be valid", i)
		}
		if !positiveFinite(candle.Open) || !positiveFinite(candle.High) ||
			!positiveFinite(candle.Low) || !positiveFinite(candle.Close) {
			return fmt.Errorf("candle %d: OHLC values must be finite and positive", i)
		}
		if candle.High < candle.Low || candle.High < candle.Open ||
			candle.High < candle.Close || candle.Low > candle.Open ||
			candle.Low > candle.Close {
			return fmt.Errorf("candle %d: OHLC range is inconsistent", i)
		}
		if i == 0 {
			continue
		}
		delta := candle.OpenTime.Sub(candles[i-1].OpenTime)
		if delta <= 0 {
			return fmt.Errorf("candle %d: timestamps must be strictly increasing without duplicates", i)
		}
		if delta != interval {
			return fmt.Errorf("candle %d: candle gap detected; expected interval %s, got %s", i, interval, delta)
		}
	}
	return nil
}

// ExtractSwingPoints finds strict local highs and lows using the configured
// number of candles on each side. A pivot at index i is only emitted after
// i+rightBars exists, so the output never labels an unconfirmed right edge as
// a confirmed swing. Equal highs/lows disqualify a pivot (strict comparison).
// An outside candle may qualify as both a swing high and a swing low; in that
// case high is emitted before low for deterministic ordering.
func ExtractSwingPoints(candles []Candle, interval time.Duration, leftBars, rightBars int) ([]SwingPoint, error) {
	if leftBars <= 0 {
		return nil, errors.New("left bars must be positive")
	}
	if rightBars <= 0 {
		return nil, errors.New("right bars must be positive")
	}
	if err := ValidateCandles(candles, interval); err != nil {
		return nil, err
	}

	points := make([]SwingPoint, 0)
	for pivot := leftBars; pivot+rightBars < len(candles); pivot++ {
		isHigh, isLow := true, true
		for offset := 1; offset <= leftBars; offset++ {
			if candles[pivot].High <= candles[pivot-offset].High {
				isHigh = false
			}
			if candles[pivot].Low >= candles[pivot-offset].Low {
				isLow = false
			}
		}
		for offset := 1; offset <= rightBars; offset++ {
			if candles[pivot].High <= candles[pivot+offset].High {
				isHigh = false
			}
			if candles[pivot].Low >= candles[pivot+offset].Low {
				isLow = false
			}
		}

		confirmedAt := pivot + rightBars
		if isHigh {
			points = append(points, SwingPoint{
				Type: SwingHigh, PivotIndex: pivot, PivotTime: candles[pivot].OpenTime,
				Price: candles[pivot].High, ConfirmedAtIndex: confirmedAt,
				ConfirmedAt: candles[confirmedAt].OpenTime,
			})
		}
		if isLow {
			points = append(points, SwingPoint{
				Type: SwingLow, PivotIndex: pivot, PivotTime: candles[pivot].OpenTime,
				Price: candles[pivot].Low, ConfirmedAtIndex: confirmedAt,
				ConfirmedAt: candles[confirmedAt].OpenTime,
			})
		}
	}
	return points, nil
}

func positiveFinite(value float64) bool {
	return !math.IsNaN(value) && !math.IsInf(value, 0) && value > 0
}
