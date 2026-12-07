package indicators

import (
	"math"
	"strings"
	"testing"
	"time"
)

func atrCandles() []Candle {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	values := []struct {
		open, high, low, close float64
	}{
		{9, 10, 8, 9},
		{10, 12, 9, 11},
		{12, 13, 10, 12},
		{14, 15, 11, 14},
	}
	candles := make([]Candle, len(values))
	for i, value := range values {
		candles[i] = Candle{
			OpenTime: start.Add(time.Duration(i) * time.Hour),
			Open:     value.open, High: value.high, Low: value.low, Close: value.close,
			Volume: 1, IsFinal: true, QualityStatus: "valid",
		}
	}
	return candles
}

func TestCalculateATRUsesTrueRangeAndWilderSmoothing(t *testing.T) {
	series, err := CalculateATR(atrCandles(), time.Hour, 3)
	if err != nil {
		t.Fatalf("CalculateATR() error = %v", err)
	}
	if series.Indicator != "atr" || series.Parameters["period"] != 3 {
		t.Fatalf("unexpected ATR metadata: %+v", series)
	}
	assertWarmup(t, series.Points[0])
	assertWarmup(t, series.Points[1])
	assertValue(t, series.Points[2], 8.0/3.0)
	assertValue(t, series.Points[3], 28.0/9.0)
}

func TestATRPeriodOneAndInsufficientData(t *testing.T) {
	candles := atrCandles()
	series, err := CalculateATR(candles, time.Hour, 1)
	if err != nil {
		t.Fatalf("CalculateATR() error = %v", err)
	}
	for i, expected := range []float64{2, 3, 3, 4} {
		assertValue(t, series.Points[i], expected)
	}

	short, err := CalculateATR(candles[:2], time.Hour, 3)
	if err != nil {
		t.Fatalf("CalculateATR() insufficient data error = %v", err)
	}
	for _, point := range short.Points {
		assertWarmup(t, point)
	}
}

func TestATRRejectsInvalidPeriodAndCandles(t *testing.T) {
	for _, period := range []int{0, -1} {
		if _, err := CalculateATR(atrCandles(), time.Hour, period); err == nil {
			t.Errorf("period %d must fail", period)
		}
	}
	bad := atrCandles()
	bad[2].QualityStatus = "suspect"
	if _, err := CalculateATR(bad, time.Hour, 2); err == nil {
		t.Fatal("suspect candle must fail")
	}
	if _, err := CalculateATR(atrCandles(), 0, 2); err == nil {
		t.Fatal("non-positive interval must fail")
	}
}

func TestATRRejectsNonFiniteTrueRangeAndSeed(t *testing.T) {
	candles := atrCandles()
	candles[0].High = math.MaxFloat64
	candles[0].Low = math.SmallestNonzeroFloat64
	candles[0].Open = candles[0].High
	candles[0].Close = candles[0].High
	candles[1].High = math.MaxFloat64
	candles[1].Low = math.SmallestNonzeroFloat64
	candles[1].Open = candles[1].High
	candles[1].Close = candles[1].High
	if _, err := CalculateATR(candles, time.Hour, 2); err == nil || !strings.Contains(err.Error(), "seed is not finite") {
		t.Fatalf("CalculateATR() error = %v, want non-finite seed error", err)
	}
}

func TestATRPreservesTimestampsAndFiniteValues(t *testing.T) {
	candles := atrCandles()
	series, err := CalculateATR(candles, time.Hour, 2)
	if err != nil {
		t.Fatalf("CalculateATR() error = %v", err)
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
