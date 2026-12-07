package patterns

import (
	"math"
	"testing"
	"time"
)

func patternCandles(highs, lows []float64) []Candle {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	candles := make([]Candle, len(highs))
	for i := range highs {
		candles[i] = Candle{
			OpenTime: start.Add(time.Duration(i) * time.Hour),
			Open:     (highs[i] + lows[i]) / 2, High: highs[i], Low: lows[i],
			Close: (highs[i] + lows[i]) / 2, IsFinal: true, QualityStatus: "valid",
		}
	}
	return candles
}

func TestExtractSwingPointsFindsStrictHighAndLow(t *testing.T) {
	candles := patternCandles(
		[]float64{10, 12, 15, 12, 11, 13, 10},
		[]float64{8, 9, 10, 7, 5, 8, 9},
	)
	points, err := ExtractSwingPoints(candles, time.Hour, 1, 1)
	if err != nil {
		t.Fatalf("ExtractSwingPoints() error = %v", err)
	}
	if len(points) != 3 {
		t.Fatalf("got %d points, want 3: %+v", len(points), points)
	}
	want := []struct {
		kind  SwingType
		index int
		price float64
	}{
		{SwingHigh, 2, 15},
		{SwingLow, 4, 5},
		{SwingHigh, 5, 13},
	}
	for i, expected := range want {
		if points[i].Type != expected.kind || points[i].PivotIndex != expected.index || points[i].Price != expected.price {
			t.Errorf("point %d = %+v, want type=%s index=%d price=%v", i, points[i], expected.kind, expected.index, expected.price)
		}
		if points[i].ConfirmedAtIndex != expected.index+1 {
			t.Errorf("point %d confirmation index = %d, want %d", i, points[i].ConfirmedAtIndex, expected.index+1)
		}
		if !points[i].ConfirmedAt.Equal(candles[expected.index+1].OpenTime) {
			t.Errorf("point %d confirmation timestamp = %s, want %s", i, points[i].ConfirmedAt, candles[expected.index+1].OpenTime)
		}
	}
}

func TestExtractSwingPointsDoesNotConfirmRightEdge(t *testing.T) {
	candles := patternCandles(
		[]float64{10, 12, 20},
		[]float64{8, 9, 10},
	)
	points, err := ExtractSwingPoints(candles, time.Hour, 1, 1)
	if err != nil {
		t.Fatalf("ExtractSwingPoints() error = %v", err)
	}
	if len(points) != 0 {
		t.Fatalf("right-edge pivot must remain unconfirmed, got %+v", points)
	}
}

func TestExtractSwingPointsRejectsEqualNeighbor(t *testing.T) {
	candles := patternCandles(
		[]float64{10, 15, 15, 10},
		[]float64{8, 9, 9, 8},
	)
	points, err := ExtractSwingPoints(candles, time.Hour, 1, 1)
	if err != nil {
		t.Fatalf("ExtractSwingPoints() error = %v", err)
	}
	if len(points) != 0 {
		t.Fatalf("equal neighboring highs/lows must not create strict pivots: %+v", points)
	}
}

func TestExtractSwingPointsCanEmitBothTypesForOutsideCandle(t *testing.T) {
	candles := patternCandles(
		[]float64{10, 20, 11},
		[]float64{8, 3, 7},
	)
	points, err := ExtractSwingPoints(candles, time.Hour, 1, 1)
	if err != nil {
		t.Fatalf("ExtractSwingPoints() error = %v", err)
	}
	if len(points) != 2 || points[0].Type != SwingHigh || points[1].Type != SwingLow {
		t.Fatalf("outside candle should emit high then low, got %+v", points)
	}
}

func TestExtractSwingPointsValidatesConfigurationAndCandles(t *testing.T) {
	candles := patternCandles([]float64{10, 12, 10}, []float64{8, 9, 8})
	if _, err := ExtractSwingPoints(candles, time.Hour, 0, 1); err == nil {
		t.Fatal("zero left bars must be rejected")
	}
	if _, err := ExtractSwingPoints(candles, time.Hour, 1, 0); err == nil {
		t.Fatal("zero right bars must be rejected")
	}
	if _, err := ExtractSwingPoints(candles, 0, 1, 1); err == nil {
		t.Fatal("non-positive interval must be rejected")
	}
	candles[1].IsFinal = false
	if _, err := ExtractSwingPoints(candles, time.Hour, 1, 1); err == nil {
		t.Fatal("provisional candle must be rejected")
	}
}

func TestValidateCandlesRejectsGapAndNonFinitePrices(t *testing.T) {
	gapped := patternCandles([]float64{10, 12, 10}, []float64{8, 9, 8})
	gapped[2].OpenTime = gapped[2].OpenTime.Add(time.Hour)
	if err := ValidateCandles(gapped, time.Hour); err == nil {
		t.Fatal("candle gap must be rejected")
	}

	invalid := patternCandles([]float64{10, 12, 10}, []float64{8, 9, 8})
	invalid[1].High = math.Inf(1)
	if err := ValidateCandles(invalid, time.Hour); err == nil {
		t.Fatal("non-finite price must be rejected")
	}
}
