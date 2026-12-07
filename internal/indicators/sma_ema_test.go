package indicators

import (
	"math"
	"strings"
	"testing"
	"time"
)

func closePriceCandles(values ...float64) []Candle {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	candles := make([]Candle, len(values))
	for i, close := range values {
		candles[i] = Candle{
			OpenTime: start.Add(time.Duration(i) * time.Hour),
			Open:     close, High: close, Low: close, Close: close,
			Volume: 1, IsFinal: true, QualityStatus: "valid",
		}
	}
	return candles
}

func TestCalculateSMA(t *testing.T) {
	candles := closePriceCandles(1, 2, 3, 4, 5)
	series, err := CalculateSMA(candles, time.Hour, 3)
	if err != nil {
		t.Fatalf("CalculateSMA() error = %v", err)
	}
	if series.Indicator != "sma" || series.Parameters["period"] != 3 {
		t.Fatalf("unexpected series metadata: %+v", series)
	}
	assertWarmup(t, series.Points[0])
	assertWarmup(t, series.Points[1])
	assertValue(t, series.Points[2], 2)
	assertValue(t, series.Points[3], 3)
	assertValue(t, series.Points[4], 4)
}

func TestCalculateEMAUsesSMASeed(t *testing.T) {
	candles := closePriceCandles(1, 2, 3, 4, 5)
	series, err := CalculateEMA(candles, time.Hour, 3)
	if err != nil {
		t.Fatalf("CalculateEMA() error = %v", err)
	}
	if series.Indicator != "ema" || series.Parameters["period"] != 3 {
		t.Fatalf("unexpected series metadata: %+v", series)
	}
	assertWarmup(t, series.Points[0])
	assertWarmup(t, series.Points[1])
	assertValue(t, series.Points[2], 2)
	assertValue(t, series.Points[3], 3)
	assertValue(t, series.Points[4], 4)
}

func TestSMAAndEMAWithPeriodOne(t *testing.T) {
	candles := closePriceCandles(4, 8, 12)
	for _, calculate := range []struct {
		name string
		fn   func([]Candle, time.Duration, int) (IndicatorSeries, error)
	}{
		{name: "SMA", fn: CalculateSMA},
		{name: "EMA", fn: CalculateEMA},
	} {
		t.Run(calculate.name, func(t *testing.T) {
			series, err := calculate.fn(candles, time.Hour, 1)
			if err != nil {
				t.Fatalf("calculate() error = %v", err)
			}
			for i, expected := range []float64{4, 8, 12} {
				assertValue(t, series.Points[i], expected)
			}
		})
	}
}

func TestSMAAndEMAInsufficientDataRemainWarmup(t *testing.T) {
	candles := closePriceCandles(10, 20)
	for _, calculate := range []struct {
		name string
		fn   func([]Candle, time.Duration, int) (IndicatorSeries, error)
	}{
		{name: "SMA", fn: CalculateSMA},
		{name: "EMA", fn: CalculateEMA},
	} {
		t.Run(calculate.name, func(t *testing.T) {
			series, err := calculate.fn(candles, time.Hour, 3)
			if err != nil {
				t.Fatalf("calculate() error = %v", err)
			}
			for _, point := range series.Points {
				assertWarmup(t, point)
			}
		})
	}
}

func TestSMAAndEMARejectInvalidInput(t *testing.T) {
	tests := []struct {
		name string
		fn   func([]Candle, time.Duration, int) (IndicatorSeries, error)
	}{
		{name: "SMA", fn: CalculateSMA},
		{name: "EMA", fn: CalculateEMA},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if _, err := test.fn(closePriceCandles(1, 2), time.Hour, 0); err == nil || !strings.Contains(err.Error(), "period must be positive") {
				t.Fatalf("zero period error = %v", err)
			}
			if _, err := test.fn(closePriceCandles(1, 2), time.Hour, -1); err == nil {
				t.Fatal("negative period must fail")
			}
			bad := closePriceCandles(1, 2)
			bad[1].IsFinal = false
			if _, err := test.fn(bad, time.Hour, 2); err == nil {
				t.Fatal("provisional candle must fail")
			}
		})
	}
}

func TestCalculateSMARejectsNonFiniteResult(t *testing.T) {
	max := math.MaxFloat64
	candles := closePriceCandles(max, max)
	if _, err := CalculateSMA(candles, time.Hour, 2); err == nil || !strings.Contains(err.Error(), "not finite") {
		t.Fatalf("CalculateSMA() error = %v, want non-finite result error", err)
	}
}

func assertWarmup(t *testing.T, point IndicatorPoint) {
	t.Helper()
	if point.Status != PointWarmup || len(point.Values) != 0 {
		t.Fatalf("expected empty warmup point, got %+v", point)
	}
}

func assertValue(t *testing.T, point IndicatorPoint, expected float64) {
	t.Helper()
	if point.Status != PointReady {
		t.Fatalf("expected ready point, got %+v", point)
	}
	value, ok := point.Values[indicatorValueKey]
	if !ok {
		t.Fatalf("missing indicator value: %+v", point)
	}
	if math.Abs(value-expected) > 1e-12 {
		t.Fatalf("value = %.15g, want %.15g", value, expected)
	}
}
