package indicators

import (
	"errors"
	"fmt"
	"math"
	"strings"
	"time"
)

const (
	// ContractVersion identifies the initial, stable indicator-series contract.
	ContractVersion = "1"
)

type Candle struct {
	OpenTime      time.Time
	Open          float64
	High          float64
	Low           float64
	Close         float64
	Volume        float64
	IsFinal       bool
	QualityStatus string
}

type PointStatus string

const (
	PointReady  PointStatus = "ready"
	PointWarmup PointStatus = "warmup"
)

type IndicatorPoint struct {
	OpenTime time.Time
	Status   PointStatus
	Values   map[string]float64
}

type IndicatorSeries struct {
	Indicator  string
	Version    string
	Parameters map[string]int
	Points     []IndicatorPoint
}

// ValidateCandles checks an ordered, contiguous series of final, valid OHLCV
// observations. Gaps are rejected rather than silently interpolated or bridged.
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
		if !finitePositive(candle.Open) || !finitePositive(candle.High) ||
			!finitePositive(candle.Low) || !finitePositive(candle.Close) {
			return fmt.Errorf("candle %d: OHLC values must be finite and positive", i)
		}
		if !finiteNonNegative(candle.Volume) {
			return fmt.Errorf("candle %d: volume must be finite and non-negative", i)
		}
		if candle.High < candle.Low || candle.High < candle.Open ||
			candle.High < candle.Close || candle.Low > candle.Open ||
			candle.Low > candle.Close {
			return fmt.Errorf("candle %d: OHLC range is inconsistent", i)
		}
		if i == 0 {
			continue
		}
		delta := candles[i].OpenTime.Sub(candles[i-1].OpenTime)
		if delta <= 0 {
			return fmt.Errorf("candle %d: timestamps must be strictly increasing without duplicates", i)
		}
		if delta != interval {
			return fmt.Errorf("candle %d: candle gap detected; expected interval %s, got %s", i, interval, delta)
		}
	}
	return nil
}

// Validate checks the versioned, timestamp-aligned output contract.
func (s IndicatorSeries) Validate() error {
	if strings.TrimSpace(s.Indicator) == "" {
		return errors.New("indicator name is required")
	}
	if s.Version != ContractVersion {
		return fmt.Errorf("unsupported indicator series version %q", s.Version)
	}
	if len(s.Points) == 0 {
		return errors.New("indicator series must contain points")
	}
	for i, point := range s.Points {
		if point.OpenTime.IsZero() {
			return fmt.Errorf("point %d: open time is required", i)
		}
		_, offset := point.OpenTime.Zone()
		if offset != 0 {
			return fmt.Errorf("point %d: open time must be UTC", i)
		}
		if i > 0 && !point.OpenTime.After(s.Points[i-1].OpenTime) {
			return fmt.Errorf("point %d: timestamps must be strictly increasing", i)
		}
		switch point.Status {
		case PointWarmup:
			if len(point.Values) != 0 {
				return fmt.Errorf("point %d: warmup point must not contain values", i)
			}
		case PointReady:
			if len(point.Values) == 0 {
				return fmt.Errorf("point %d: ready point must contain values", i)
			}
		default:
			return fmt.Errorf("point %d: unsupported status %q", i, point.Status)
		}
		for key, value := range point.Values {
			if strings.TrimSpace(key) == "" {
				return fmt.Errorf("point %d: value names must not be blank", i)
			}
			if !finite(value) {
				return fmt.Errorf("point %d: value %q must be finite", i, key)
			}
		}
	}
	return nil
}

func finite(value float64) bool {
	return !math.IsNaN(value) && !math.IsInf(value, 0)
}

func finitePositive(value float64) bool {
	return finite(value) && value > 0
}

func finiteNonNegative(value float64) bool {
	return finite(value) && value >= 0
}
