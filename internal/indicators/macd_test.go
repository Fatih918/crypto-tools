package indicators

import (
	"math"
	"testing"
	"time"
)

func assertMACDValues(t *testing.T, point IndicatorPoint, macd, signal, histogram float64) {
	t.Helper()
	if point.Status != PointReady {
		t.Fatalf("expected ready MACD point, got %+v", point)
	}
	for key, want := range map[string]float64{
		"macd": macd, "signal": signal, "histogram": histogram,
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

func TestCalculateMACDUsesEMAComponentsAndSignalSeed(t *testing.T) {
	candles := closePriceCandles(1, 2, 4, 3, 6, 5, 8)
	series, err := CalculateMACD(candles, time.Hour, 2, 3, 2)
	if err != nil {
		t.Fatalf("CalculateMACD() error = %v", err)
	}
	if series.Indicator != "macd" ||
		series.Parameters["fast_period"] != 2 ||
		series.Parameters["slow_period"] != 3 ||
		series.Parameters["signal_period"] != 2 {
		t.Fatalf("unexpected MACD metadata: %+v", series)
	}
	if len(series.Points) != len(candles) {
		t.Fatalf("got %d points, want %d", len(series.Points), len(candles))
	}
	assertWarmup(t, series.Points[0])
	assertWarmup(t, series.Points[1])
	assertWarmup(t, series.Points[2])
	assertMACDValues(t, series.Points[3], 0.3888888888888884, 0.6111111111111107, -0.22222222222222232)
	assertMACDValues(t, series.Points[4], 0.6851851851851851, 0.6604938271604937, 0.024691358024691468)
	assertMACDValues(t, series.Points[5], 0.33950617283950546, 0.4465020576131682, -0.10699588477366273)
	assertMACDValues(t, series.Points[6], 0.6687242798353896, 0.5946502057613158, 0.07407407407407385)
}

func TestMACDDefaultPeriodsWarmupBoundary(t *testing.T) {
	values := make([]float64, 35)
	for i := range values {
		values[i] = float64(i + 1)
	}
	series, err := CalculateMACD(closePriceCandles(values...), time.Hour, 12, 26, 9)
	if err != nil {
		t.Fatalf("CalculateMACD() error = %v", err)
	}
	for i := 0; i < 33; i++ {
		assertWarmup(t, series.Points[i])
	}
	if series.Points[33].Status != PointReady || series.Points[34].Status != PointReady {
		t.Fatalf("expected first ready point at index 33, got statuses %q and %q", series.Points[33].Status, series.Points[34].Status)
	}
}

func TestMACDInsufficientDataRemainsWarmup(t *testing.T) {
	series, err := CalculateMACD(closePriceCandles(1, 2, 3), time.Hour, 2, 3, 2)
	if err != nil {
		t.Fatalf("CalculateMACD() error = %v", err)
	}
	for _, point := range series.Points {
		assertWarmup(t, point)
	}
}

func TestMACDRejectsInvalidPeriodsAndCandles(t *testing.T) {
	candles := closePriceCandles(1, 2, 3, 4)
	tests := []struct {
		name   string
		fast   int
		slow   int
		signal int
	}{
		{name: "zero fast", fast: 0, slow: 3, signal: 2},
		{name: "negative slow", fast: 2, slow: -3, signal: 2},
		{name: "zero signal", fast: 2, slow: 3, signal: 0},
		{name: "equal fast and slow", fast: 3, slow: 3, signal: 2},
		{name: "fast exceeds slow", fast: 4, slow: 3, signal: 2},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if _, err := CalculateMACD(candles, time.Hour, test.fast, test.slow, test.signal); err == nil {
				t.Fatal("invalid MACD periods must fail")
			}
		})
	}
	bad := closePriceCandles(1, 2, 3, 4)
	bad[2].IsFinal = false
	if _, err := CalculateMACD(bad, time.Hour, 2, 3, 2); err == nil {
		t.Fatal("provisional candle must fail")
	}
}

func TestMACDPointsPreserveInputTimestampsAndFiniteValues(t *testing.T) {
	candles := closePriceCandles(1, 2, 4, 3, 6, 5, 8)
	series, err := CalculateMACD(candles, time.Hour, 2, 3, 2)
	if err != nil {
		t.Fatalf("CalculateMACD() error = %v", err)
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
