package indicators

import (
	"fmt"
	"math"
	"time"
)

// CalculateATR calculates Average True Range using Wilder smoothing. The first
// true range is high-low because no previous close exists. The initial ATR is
// the arithmetic mean of the first period true ranges; subsequent values use
// ((period-1)*previousATR + currentTR) / period.
func CalculateATR(candles []Candle, interval time.Duration, period int) (IndicatorSeries, error) {
	if err := validatePeriod(period); err != nil {
		return IndicatorSeries{}, err
	}
	if err := ValidateCandles(candles, interval); err != nil {
		return IndicatorSeries{}, err
	}

	series := newSeries("atr", period, len(candles))
	var seedSum float64
	var atr float64

	for i, candle := range candles {
		trueRange := candle.High - candle.Low
		if i > 0 {
			previousClose := candles[i-1].Close
			trueRange = math.Max(trueRange, math.Abs(candle.High-previousClose))
			trueRange = math.Max(trueRange, math.Abs(candle.Low-previousClose))
		}
		if !finite(trueRange) || trueRange < 0 {
			return IndicatorSeries{}, fmt.Errorf("ATR true range is not finite at candle %d", i)
		}

		if i < period {
			seedSum += trueRange
			if !finite(seedSum) {
				return IndicatorSeries{}, fmt.Errorf("ATR seed is not finite at candle %d", i)
			}
			if i < period-1 {
				series.Points = append(series.Points, warmupPoint(candle.OpenTime))
				continue
			}
			atr = seedSum / float64(period)
		} else {
			atr = (float64(period-1)*atr + trueRange) / float64(period)
		}
		if !finite(atr) {
			return IndicatorSeries{}, fmt.Errorf("ATR result is not finite at candle %d", i)
		}
		series.Points = append(series.Points, readyPoint(candle.OpenTime, atr))
	}
	return series, series.Validate()
}
