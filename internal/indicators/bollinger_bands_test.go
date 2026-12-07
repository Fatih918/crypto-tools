package indicators

import (
	"math"
	"strings"
	"testing"
	"time"
)

func assertBollingerValues(t *testing.T, point IndicatorPoint, upper, middle, lower float64) {
	t.Helper()
	if point.Status != PointReady {
		t.Fatalf("expected ready Bollinger point, got %+v", point)
	}
	for key, want := range map[string]float64{
		"upper": upper, "middle": middle, "lower": lower,
	} {
		got, ok := point.Values[key]
		if !ok {
			t.Fatalf("missing %q value in %+v", key, point.Values)
		}
		if math.Abs(got-want) > 1e-12 {
			t.Errorf("%s = %.15g, want %.15g", key, got, want)
		}
	}
}

func TestCalculateBollingerBandsUsesPopulationDeviation(t *testing.T) {
	series, err := CalculateBollingerBands(closePriceCandles(1, 2, 3, 4, 5), time.Hour, 3, 2)
	if err != nil {
		t.Fatalf("CalculateBollingerBands() error = %v", err)
	}
	if series.Indicator != "bollinger_bands" ||
		series.Parameters["period"] != 3 ||
		series.Parameters["stddev_multiplier"] != 2 {
		t.Fatalf("unexpected Bollinger metadata: %+v", series)
	}
	assertWarmup(t, series.Points[0])
	assertWarmup(t, series.Points[1])
	deviation := math.Sqrt(2.0 / 3.0)
	assertBollingerValues(t, series.Points[2], 2+2*deviation, 2, 2-2*deviation)
	assertBollingerValues(t, series.Points[3], 3+2*deviation, 3, 3-2*deviation)
	assertBollingerValues(t, series.Points[4], 4+2*deviation, 4, 4-2*deviation)
}

func TestBollingerBandsPeriodOneAndInsufficientData(t *testing.T) {
	series, err := CalculateBollingerBands(closePriceCandles(4, 8, 12), time.Hour, 1, 2)
	if err != nil {
		t.Fatalf("CalculateBollingerBands() period one error = %v", err)
	}
	for i, expected := range []float64{4, 8, 12} {
		assertBollingerValues(t, series.Points[i], expected, expected, expected)
	}

	short, err := CalculateBollingerBands(closePriceCandles(4, 8), time.Hour, 3, 2)
	if err != nil {
		t.Fatalf("CalculateBollingerBands() insufficient data error = %v", err)
	}
	for _, point := range short.Points {
		assertWarmup(t, point)
	}
}

func TestBollingerBandsRejectsInvalidParametersAndCandles(t *testing.T) {
	candles := closePriceCandles(1, 2, 3)
	for _, test := range []struct {
		name       string
		period     int
		multiplier int
	}{
		{name: "zero period", period: 0, multiplier: 2},
		{name: "negative period", period: -1, multiplier: 2},
		{name: "zero multiplier", period: 2, multiplier: 0},
		{name: "negative multiplier", period: 2, multiplier: -1},
	} {
		t.Run(test.name, func(t *testing.T) {
			if _, err := CalculateBollingerBands(candles, time.Hour, test.period, test.multiplier); err == nil {
				t.Fatal("invalid parameters must fail")
			}
		})
	}
	bad := closePriceCandles(1, 2, 3)
	bad[1].IsFinal = false
	if _, err := CalculateBollingerBands(bad, time.Hour, 2, 2); err == nil {
		t.Fatal("provisional candle must fail")
	}
	if _, err := CalculateBollingerBands(candles, 0, 2, 2); err == nil {
		t.Fatal("non-positive interval must fail")
	}
}

func TestBollingerBandsRejectsNonFiniteVariance(t *testing.T) {
	max := math.MaxFloat64
	candles := closePriceCandles(max/2, max/2, max/2)
	candles[1].Close = max
	candles[1].Open = max
	candles[1].High = max
	candles[1].Low = max / 2
	candles[2].Close = max / 2
	candles[2].Open = max / 2
	candles[2].High = max / 2
	candles[2].Low = max / 2
	if _, err := CalculateBollingerBands(candles, time.Hour, 2, 2); err == nil || !strings.Contains(err.Error(), "not finite") {
		t.Fatalf("CalculateBollingerBands() error = %v, want non-finite calculation error", err)
	}
}

func TestBollingerBandsPreservesTimestampsAndFiniteValues(t *testing.T) {
	candles := closePriceCandles(1, 2, 4, 3, 6)
	series, err := CalculateBollingerBands(candles, time.Hour, 3, 2)
	if err != nil {
		t.Fatalf("CalculateBollingerBands() error = %v", err)
	}
	for i, point := range series.Points {
		if !point.OpenTime.Equal(candles[i].OpenTime) {
			t.Errorf("point %d timestamp = %s, want %s", i, point.OpenTime, candles[i].OpenTime)
		}
		for key, value := range point.Values {
			if math.IsNaN(value) || math.IsInf(value, 0) {
				t.Errorf("point %d value %q is not finite: %v", i, key, value)
			}
		}
	}
}
