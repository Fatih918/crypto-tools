package patterns

import (
	"math"
	"testing"
	"time"
)

func TestMeasureSwingLegs(t *testing.T) {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	points := []SwingPoint{
		{Type: SwingLow, PivotIndex: 2, PivotTime: start, Price: 100, ConfirmedAtIndex: 3, ConfirmedAt: start.Add(time.Hour)},
		{Type: SwingHigh, PivotIndex: 8, PivotTime: start.Add(6 * time.Hour), Price: 125, ConfirmedAtIndex: 9, ConfirmedAt: start.Add(7 * time.Hour)},
		{Type: SwingLow, PivotIndex: 12, PivotTime: start.Add(10 * time.Hour), Price: 100, ConfirmedAtIndex: 13, ConfirmedAt: start.Add(11 * time.Hour)},
	}
	legs, err := MeasureSwingLegs(points)
	if err != nil {
		t.Fatalf("MeasureSwingLegs() error = %v", err)
	}
	if len(legs) != 2 {
		t.Fatalf("got %d legs, want 2", len(legs))
	}
	if legs[0].Direction != SwingUp || legs[0].Bars != 6 ||
		legs[0].Elapsed != 6*time.Hour || legs[0].PriceChange != 25 ||
		legs[0].PercentChange != 25 {
		t.Fatalf("unexpected upward leg: %+v", legs[0])
	}
	if legs[1].Direction != SwingDown || legs[1].Bars != 4 ||
		legs[1].Elapsed != 4*time.Hour || legs[1].PriceChange != -25 ||
		legs[1].PercentChange != -20 {
		t.Fatalf("unexpected downward leg: %+v", legs[1])
	}
}

func TestMeasureSwingLegsEmptyAndSinglePoint(t *testing.T) {
	legs, err := MeasureSwingLegs(nil)
	if err != nil || legs == nil || len(legs) != 0 {
		t.Fatalf("empty input = %#v, %v; want non-nil empty slice", legs, err)
	}
	pointTime := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	point := SwingPoint{Type: SwingHigh, PivotIndex: 1, PivotTime: pointTime,
		Price: 10, ConfirmedAtIndex: 2, ConfirmedAt: pointTime.Add(time.Minute)}
	legs, err = MeasureSwingLegs([]SwingPoint{point})
	if err != nil || legs == nil || len(legs) != 0 {
		t.Fatalf("single point = %#v, %v; want non-nil empty slice", legs, err)
	}
}

func TestMeasureSwingLegsRejectsUnnormalizedSequence(t *testing.T) {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	points := []SwingPoint{
		{Type: SwingHigh, PivotIndex: 1, PivotTime: start, Price: 10, ConfirmedAtIndex: 2, ConfirmedAt: start.Add(time.Minute)},
		{Type: SwingHigh, PivotIndex: 3, PivotTime: start.Add(2 * time.Minute), Price: 12, ConfirmedAtIndex: 4, ConfirmedAt: start.Add(3 * time.Minute)},
	}
	if _, err := MeasureSwingLegs(points); err == nil {
		t.Fatal("expected same-type adjacent points to be rejected")
	}
}

func TestMeasureSwingLegsRejectsNonFinitePercentChange(t *testing.T) {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	points := []SwingPoint{
		{Type: SwingLow, PivotIndex: 1, PivotTime: start, Price: math.SmallestNonzeroFloat64, ConfirmedAtIndex: 2, ConfirmedAt: start.Add(time.Minute)},
		{Type: SwingHigh, PivotIndex: 2, PivotTime: start.Add(time.Minute), Price: math.MaxFloat64, ConfirmedAtIndex: 3, ConfirmedAt: start.Add(2 * time.Minute)},
	}
	if _, err := MeasureSwingLegs(points); err == nil {
		t.Fatal("expected non-finite percentage movement to be rejected")
	}
}

func TestMeasureSwingLegsAllowsOutsideCandleZeroDuration(t *testing.T) {
	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	points := []SwingPoint{
		{Type: SwingHigh, PivotIndex: 4, PivotTime: at, Price: 120, ConfirmedAtIndex: 6, ConfirmedAt: at.Add(2 * time.Hour)},
		{Type: SwingLow, PivotIndex: 4, PivotTime: at, Price: 80, ConfirmedAtIndex: 6, ConfirmedAt: at.Add(2 * time.Hour)},
	}
	legs, err := MeasureSwingLegs(points)
	if err != nil {
		t.Fatalf("MeasureSwingLegs() error = %v", err)
	}
	if len(legs) != 1 || legs[0].Bars != 0 || legs[0].Elapsed != 0 ||
		legs[0].Direction != SwingDown || legs[0].PriceChange != -40 {
		t.Fatalf("unexpected outside-candle leg: %+v", legs)
	}
}
