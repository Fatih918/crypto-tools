package indicators

import (
	"fmt"
	"time"
)

const indicatorValueKey = "value"

// CalculateSMA calculates a close-price simple moving average. The first
// period-1 points are warmup points; the first value is aligned to candle
// period-1. Every candle is validated before calculation.
func CalculateSMA(candles []Candle, interval time.Duration, period int) (IndicatorSeries, error) {
	if err := validatePeriod(period); err != nil {
		return IndicatorSeries{}, err
	}
	if err := ValidateCandles(candles, interval); err != nil {
		return IndicatorSeries{}, err
	}

	series := newSeries("sma", period, len(candles))
	var sum float64
	for i, candle := range candles {
		sum += candle.Close
		if i >= period {
			sum -= candles[i-period].Close
		}
		if i < period-1 {
			series.Points = append(series.Points, warmupPoint(candle.OpenTime))
			continue
		}
		value := sum / float64(period)
		if !finite(value) {
			return IndicatorSeries{}, fmt.Errorf("SMA result is not finite at candle %d", i)
		}
		series.Points = append(series.Points, readyPoint(candle.OpenTime, value))
	}
	return series, series.Validate()
}

// CalculateEMA calculates a close-price exponential moving average. It uses
// alpha=2/(period+1), seeds the first EMA with the first complete SMA window,
// and then applies the recursive EMA formula.
func CalculateEMA(candles []Candle, interval time.Duration, period int) (IndicatorSeries, error) {
	if err := validatePeriod(period); err != nil {
		return IndicatorSeries{}, err
	}
	if err := ValidateCandles(candles, interval); err != nil {
		return IndicatorSeries{}, err
	}

	series := newSeries("ema", period, len(candles))
	var seedSum float64
	var ema float64
	alpha := 2.0 / (float64(period) + 1.0)

	for i, candle := range candles {
		if i < period {
			seedSum += candle.Close
			if i < period-1 {
				series.Points = append(series.Points, warmupPoint(candle.OpenTime))
				continue
			}
			ema = seedSum / float64(period)
		} else {
			ema = alpha*candle.Close + (1-alpha)*ema
		}
		if !finite(ema) {
			return IndicatorSeries{}, fmt.Errorf("EMA result is not finite at candle %d", i)
		}
		series.Points = append(series.Points, readyPoint(candle.OpenTime, ema))
	}
	return series, series.Validate()
}

func validatePeriod(period int) error {
	if period <= 0 {
		return fmt.Errorf("period must be positive")
	}
	return nil
}

func newSeries(name string, period, capacity int) IndicatorSeries {
	return IndicatorSeries{
		Indicator:  name,
		Version:    ContractVersion,
		Parameters: map[string]int{"period": period},
		Points:     make([]IndicatorPoint, 0, capacity),
	}
}

func warmupPoint(openTime time.Time) IndicatorPoint {
	return IndicatorPoint{OpenTime: openTime, Status: PointWarmup, Values: map[string]float64{}}
}

func readyPoint(openTime time.Time, value float64) IndicatorPoint {
	return IndicatorPoint{
		OpenTime: openTime,
		Status:   PointReady,
		Values:   map[string]float64{indicatorValueKey: value},
	}
}
