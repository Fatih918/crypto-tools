package indicators

import (
	"fmt"
	"time"
)

// CalculateRSI calculates the close-price Relative Strength Index using
// Wilder's smoothing. The first period price changes seed average gain/loss;
// therefore the first period output points are warmup points.
func CalculateRSI(candles []Candle, interval time.Duration, period int) (IndicatorSeries, error) {
	if err := validatePeriod(period); err != nil {
		return IndicatorSeries{}, err
	}
	if err := ValidateCandles(candles, interval); err != nil {
		return IndicatorSeries{}, err
	}

	series := newSeries("rsi", period, len(candles))
	for i := 0; i < len(candles) && i < period; i++ {
		series.Points = append(series.Points, warmupPoint(candles[i].OpenTime))
	}
	if len(candles) <= period {
		return series, series.Validate()
	}

	var averageGain, averageLoss float64
	for i := 1; i <= period; i++ {
		gain, loss := priceChange(candles[i-1].Close, candles[i].Close)
		averageGain += (gain - averageGain) / float64(i)
		averageLoss += (loss - averageLoss) / float64(i)
	}
	value, err := rsiValue(averageGain, averageLoss)
	if err != nil {
		return IndicatorSeries{}, fmt.Errorf("RSI result is invalid at candle %d: %w", period, err)
	}
	series.Points = append(series.Points, readyPoint(candles[period].OpenTime, value))

	for i := period + 1; i < len(candles); i++ {
		gain, loss := priceChange(candles[i-1].Close, candles[i].Close)
		averageGain += (gain - averageGain) / float64(period)
		averageLoss += (loss - averageLoss) / float64(period)
		value, err = rsiValue(averageGain, averageLoss)
		if err != nil {
			return IndicatorSeries{}, fmt.Errorf("RSI result is invalid at candle %d: %w", i, err)
		}
		series.Points = append(series.Points, readyPoint(candles[i].OpenTime, value))
	}
	return series, series.Validate()
}

func priceChange(previous, current float64) (gain, loss float64) {
	change := current - previous
	if change > 0 {
		return change, 0
	}
	if change < 0 {
		return 0, -change
	}
	return 0, 0
}

func rsiValue(averageGain, averageLoss float64) (float64, error) {
	if !finiteNonNegative(averageGain) || !finiteNonNegative(averageLoss) {
		return 0, fmt.Errorf("average gain and loss must be finite and non-negative")
	}
	if averageLoss == 0 {
		if averageGain == 0 {
			return 50, nil
		}
		return 100, nil
	}
	if averageGain == 0 {
		return 0, nil
	}

	// Keep the ratio bounded by one to avoid overflow in gain/loss sums.
	if averageGain >= averageLoss {
		ratio := averageLoss / averageGain
		return 100 - 100*ratio/(1+ratio), nil
	}
	ratio := averageGain / averageLoss
	return 100 * ratio / (1 + ratio), nil
}
