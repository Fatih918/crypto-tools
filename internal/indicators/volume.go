package indicators

import (
	"fmt"
	"time"
)

// VolumeUnit declares the unit already represented by Candle.Volume. It is a
// caller assertion, not a conversion request; the indicator never derives
// quote volume from base volume or vice versa.
type VolumeUnit string

const (
	VolumeUnitBase  VolumeUnit = "base"
	VolumeUnitQuote VolumeUnit = "quote"
)

func validateVolumeUnit(unit VolumeUnit) error {
	switch unit {
	case VolumeUnitBase, VolumeUnitQuote:
		return nil
	default:
		return fmt.Errorf("volume unit must be %q or %q", VolumeUnitBase, VolumeUnitQuote)
	}
}

// CalculateVolumeSMA calculates a simple moving average of Candle.Volume. The
// caller must declare whether those values are base or quote volume. The unit
// is embedded in the indicator identifier because series parameters are
// integer-only in contract version 1.
func CalculateVolumeSMA(candles []Candle, interval time.Duration, period int, unit VolumeUnit) (IndicatorSeries, error) {
	if err := validatePeriod(period); err != nil {
		return IndicatorSeries{}, err
	}
	if err := validateVolumeUnit(unit); err != nil {
		return IndicatorSeries{}, err
	}
	if err := ValidateCandles(candles, interval); err != nil {
		return IndicatorSeries{}, err
	}

	series := newSeries("volume_sma_"+string(unit), period, len(candles))
	var sum float64
	for i, candle := range candles {
		sum += candle.Volume
		if !finite(sum) {
			return IndicatorSeries{}, fmt.Errorf("volume SMA rolling sum is not finite at candle %d", i)
		}
		if i >= period {
			sum -= candles[i-period].Volume
		}
		if !finite(sum) {
			return IndicatorSeries{}, fmt.Errorf("volume SMA rolling sum is not finite at candle %d", i)
		}
		if i < period-1 {
			series.Points = append(series.Points, warmupPoint(candle.OpenTime))
			continue
		}
		value := sum / float64(period)
		if !finite(value) {
			return IndicatorSeries{}, fmt.Errorf("volume SMA result is not finite at candle %d", i)
		}
		series.Points = append(series.Points, readyPoint(candle.OpenTime, value))
	}
	return series, series.Validate()
}

// CalculateOBV calculates On-Balance Volume using the caller-declared unit of
// Candle.Volume. The first point is warmup because OBV needs a previous close
// to determine direction. Each later candle adds volume on an up-close,
// subtracts it on a down-close, and carries the previous value on an unchanged
// close.
func CalculateOBV(candles []Candle, interval time.Duration, unit VolumeUnit) (IndicatorSeries, error) {
	if err := validateVolumeUnit(unit); err != nil {
		return IndicatorSeries{}, err
	}
	if err := ValidateCandles(candles, interval); err != nil {
		return IndicatorSeries{}, err
	}

	series := IndicatorSeries{
		Indicator:  "obv_" + string(unit),
		Version:    ContractVersion,
		Parameters: map[string]int{},
		Points:     make([]IndicatorPoint, 0, len(candles)),
	}
	var obv float64
	for i, candle := range candles {
		if i == 0 {
			series.Points = append(series.Points, warmupPoint(candle.OpenTime))
			continue
		}
		switch {
		case candle.Close > candles[i-1].Close:
			obv += candle.Volume
		case candle.Close < candles[i-1].Close:
			obv -= candle.Volume
		}
		if !finite(obv) {
			return IndicatorSeries{}, fmt.Errorf("OBV result is not finite at candle %d", i)
		}
		series.Points = append(series.Points, readyPoint(candle.OpenTime, obv))
	}
	return series, series.Validate()
}
