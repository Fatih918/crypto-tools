package indicators

import (
	"fmt"
	"time"
)

// CalculateMACD calculates the Moving Average Convergence Divergence from
// close prices. Output becomes ready only when both EMAs and the signal EMA
// are ready. The signal EMA is seeded from the first complete window of MACD
// line values.
func CalculateMACD(candles []Candle, interval time.Duration, fastPeriod, slowPeriod, signalPeriod int) (IndicatorSeries, error) {
	if fastPeriod <= 0 || slowPeriod <= 0 || signalPeriod <= 0 {
		return IndicatorSeries{}, fmt.Errorf("MACD periods must all be positive")
	}
	if fastPeriod >= slowPeriod {
		return IndicatorSeries{}, fmt.Errorf("MACD fast period must be less than slow period")
	}

	fast, err := CalculateEMA(candles, interval, fastPeriod)
	if err != nil {
		return IndicatorSeries{}, fmt.Errorf("calculate MACD fast EMA: %w", err)
	}
	slow, err := CalculateEMA(candles, interval, slowPeriod)
	if err != nil {
		return IndicatorSeries{}, fmt.Errorf("calculate MACD slow EMA: %w", err)
	}

	series := IndicatorSeries{
		Indicator: "macd",
		Version:   ContractVersion,
		Parameters: map[string]int{
			"fast_period":   fastPeriod,
			"slow_period":   slowPeriod,
			"signal_period": signalPeriod,
		},
		Points: make([]IndicatorPoint, 0, len(candles)),
	}

	var signalSeed float64
	var signalEMA float64
	signalAlpha := 2.0 / (float64(signalPeriod) + 1.0)
	signalCount := 0

	for i := range candles {
		if fast.Points[i].Status != PointReady || slow.Points[i].Status != PointReady {
			series.Points = append(series.Points, warmupPoint(candles[i].OpenTime))
			continue
		}

		macdLine := fast.Points[i].Values[indicatorValueKey] - slow.Points[i].Values[indicatorValueKey]
		if !finite(macdLine) {
			return IndicatorSeries{}, fmt.Errorf("MACD line is not finite at candle %d", i)
		}

		if signalCount < signalPeriod {
			signalSeed += macdLine
			signalCount++
			if !finite(signalSeed) {
				return IndicatorSeries{}, fmt.Errorf("MACD signal seed is not finite at candle %d", i)
			}
			if signalCount < signalPeriod {
				series.Points = append(series.Points, warmupPoint(candles[i].OpenTime))
				continue
			}
			signalEMA = signalSeed / float64(signalPeriod)
		} else {
			signalEMA = signalAlpha*macdLine + (1-signalAlpha)*signalEMA
		}

		histogram := macdLine - signalEMA
		if !finite(signalEMA) || !finite(histogram) {
			return IndicatorSeries{}, fmt.Errorf("MACD signal or histogram is not finite at candle %d", i)
		}
		series.Points = append(series.Points, IndicatorPoint{
			OpenTime: candles[i].OpenTime,
			Status:   PointReady,
			Values: map[string]float64{
				"macd":      macdLine,
				"signal":    signalEMA,
				"histogram": histogram,
			},
		})
	}

	return series, series.Validate()
}
