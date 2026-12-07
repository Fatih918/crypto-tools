package indicators

import (
	"math"
	"strings"
	"testing"
	"time"
)

func TestCalculateRSIUsesWilderSmoothing(t *testing.T) {
	series, err := CalculateRSI(closePriceCandles(1, 2, 1, 2, 1), time.Hour, 2)
	if err != nil {
		t.Fatalf("CalculateRSI() error = %v", err)
	}
	if series.Indicator != "rsi" || series.Parameters["period"] != 2 {
		t.Fatalf("unexpected series metadata: %+v", series)
	}
	assertWarmup(t, series.Points[0])
	assertWarmup(t, series.Points[1])
	assertValue(t, series.Points[2], 50)
	assertValue(t, series.Points[3], 75)
	assertValue(t, series.Points[4], 87.5)
}

func TestRSIMonotonicAndFlatSeries(t *testing.T) {
	tests := []struct {
		name   string
		closes []float64
		want   float64
	}{
		{name: "strictly rising", closes: []float64{1, 2, 3, 4}, want: 100},
		{name: "strictly falling", closes: []float64{4, 3, 2, 1}, want: 0},
		{name: "flat", closes: []float64{5, 5, 5, 5}, want: 50},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			series, err := CalculateRSI(closePriceCandles(test.closes...), time.Hour, 2)
			if err != nil {
				t.Fatalf("CalculateRSI() error = %v", err)
			}
			assertValue(t, series.Points[2], test.want)
			assertValue(t, series.Points[3], test.want)
		})
	}
}

func TestRSIPeriodOne(t *testing.T) {
	series, err := CalculateRSI(closePriceCandles(4, 8, 6, 6), time.Hour, 1)
	if err != nil {
		t.Fatalf("CalculateRSI() error = %v", err)
	}
	assertWarmup(t, series.Points[0])
	assertValue(t, series.Points[1], 100)
	assertValue(t, series.Points[2], 50)
	assertValue(t, series.Points[3], 50)
}

func TestRSIInsufficientDataRemainsWarmup(t *testing.T) {
	for _, count := range []int{1, 2} {
		candles := closePriceCandles(10, 20)[:count]
		series, err := CalculateRSI(candles, time.Hour, 2)
		if err != nil {
			t.Fatalf("CalculateRSI() with %d candles error = %v", count, err)
		}
		for _, point := range series.Points {
			assertWarmup(t, point)
		}
	}
}

func TestRSIRejectsInvalidPeriodAndCandles(t *testing.T) {
	for _, period := range []int{0, -1} {
		if _, err := CalculateRSI(closePriceCandles(1, 2), time.Hour, period); err == nil {
			t.Fatalf("period %d must fail", period)
		}
	}
	bad := closePriceCandles(1, 2, 3)
	bad[2].IsFinal = false
	if _, err := CalculateRSI(bad, time.Hour, 2); err == nil {
		t.Fatal("provisional candle must fail")
	}
	if _, err := CalculateRSI(closePriceCandles(1, 2, 3), 0, 2); err == nil {
		t.Fatal("non-positive interval must fail")
	}
}

func TestRSIOutputIsTimestampAlignedAndFinite(t *testing.T) {
	candles := closePriceCandles(1, 3, 2, 5)
	series, err := CalculateRSI(candles, time.Hour, 2)
	if err != nil {
		t.Fatalf("CalculateRSI() error = %v", err)
	}
	if len(series.Points) != len(candles) {
		t.Fatalf("got %d points, want %d", len(series.Points), len(candles))
	}
	for i, point := range series.Points {
		if !point.OpenTime.Equal(candles[i].OpenTime) {
			t.Errorf("point %d timestamp = %s, want %s", i, point.OpenTime, candles[i].OpenTime)
		}
		for _, value := range point.Values {
			if math.IsNaN(value) || math.IsInf(value, 0) {
				t.Errorf("point %d contains non-finite value %v", i, value)
			}
		}
	}
	if _, err := CalculateRSI(closePriceCandles(1, 2), time.Hour, 0); err == nil || !strings.Contains(err.Error(), "period must be positive") {
		t.Fatalf("invalid period error = %v", err)
	}
}
