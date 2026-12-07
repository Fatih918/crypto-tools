package indicators

import (
	"fmt"
	"math"
	"time"
)

// CalculateBollingerBands calculates close-price Bollinger Bands using an SMA
// basis and population standard deviation over the same complete window.
// The multiplier is a positive integer so it is fully represented in the
// version-1 integer parameter metadata contract.
func CalculateBollingerBands(candles []Candle, interval time.Duration, period, stddevMultiplier int) (IndicatorSeries, error) {
	if err := validatePeriod(period); err != nil {
		return IndicatorSeries{}, err
	}
	if stddevMultiplier <= 0 {
		return IndicatorSeries{}, fmt.Errorf("standard deviation multiplier must be positive")
	}
	if err := ValidateCandles(candles, interval); err != nil {
		return IndicatorSeries{}, err
	}

	basis, err := CalculateSMA(candles, interval, period)
	if err != nil {
		return IndicatorSeries{}, fmt.Errorf("calculate Bollinger basis: %w", err)
	}

	series := IndicatorSeries{
		Indicator: "bollinger_bands",
		Version:   ContractVersion,
		Parameters: map[string]int{
			"period":             period,
			"stddev_multiplier": stddevMultiplier,
		},
		Points: make([]IndicatorPoint, 0, len(candles)),
	}

	for i, candle := range candles {
		if i < period-1 {
			series.Points = append(series.Points, warmupPoint(candle.OpenTime))
			continue
		}

		middle := basis.Points[i].Values[indicatorValueKey]
		var squaredDeviationSum float64
		for j := i - period + 1; j <= i; j++ {
			delta := candles[j].Close - middle
			squaredDeviation := delta * delta
			if !finite(squaredDeviation) {
				return IndicatorSeries{}, fmt.Errorf("Bollinger variance is not finite at candle %d", i)
			}
			squaredDeviationSum += squaredDeviation
			if !finite(squaredDeviationSum) {
				return IndicatorSeries{}, fmt.Errorf("Bollinger variance sum is not finite at candle %d", i)
			}
		}

		populationVariance := squaredDeviationSum / float64(period)
		if !finite(populationVariance) || populationVariance < 0 {
			return IndicatorSeries{}, fmt.Errorf("Bollinger population variance is invalid at candle %d", i)
		}
		standardDeviation := math.Sqrt(populationVariance)
		bandWidth := float64(stddevMultiplier) * standardDeviation
		upper := middle + bandWidth
		lower := middle - bandWidth
		if !finite(standardDeviation) || !finite(bandWidth) || !finite(upper) || !finite(lower) {
			return IndicatorSeries{}, fmt.Errorf("Bollinger band result is not finite at candle %d", i)
		}

		series.Points = append(series.Points, IndicatorPoint{
			OpenTime: candle.OpenTime,
			Status:   PointReady,
			Values: map[string]float64{
				"upper":  upper,
				"middle": middle,
				"lower":  lower,
			},
		})
	}
	return series, series.Validate()
}
