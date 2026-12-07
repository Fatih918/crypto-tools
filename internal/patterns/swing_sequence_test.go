package patterns

import (
	"math"
	"testing"
	"time"
)

func swingPoint(kind SwingType, index, confirmedIndex int, price float64) SwingPoint {
	pivotTime := time.Date(2026, 1, 1, index, 0, 0, 0, time.UTC)
	confirmedTime := time.Date(2026, 1, 1, confirmedIndex, 0, 0, 0, time.UTC)
	return SwingPoint{
		Type: kind, PivotIndex: index, PivotTime: pivotTime, Price: price,
		ConfirmedAtIndex: confirmedIndex, ConfirmedAt: confirmedTime,
	}
}

func TestNormalizeSwingPointsKeepsMoreExtremeConsecutivePivots(t *testing.T) {
	points := []SwingPoint{
		swingPoint(SwingHigh, 1, 2, 10),
		swingPoint(SwingHigh, 3, 4, 12),
		swingPoint(SwingLow, 5, 6, 7),
		swingPoint(SwingLow, 7, 8, 5),
		swingPoint(SwingHigh, 9, 10, 11),
	}

	got, err := NormalizeSwingPoints(points)
	if err != nil {
		t.Fatalf("NormalizeSwingPoints() error = %v", err)
	}
	want := []SwingPoint{points[1], points[3], points[4]}
	if len(got) != len(want) {
		t.Fatalf("got %d points, want %d: %+v", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("point %d = %+v, want %+v", i, got[i], want[i])
		}
	}
}

func TestNormalizeSwingPointsRetainsEarlierPointOnEqualPrice(t *testing.T) {
	first := swingPoint(SwingHigh, 1, 2, 10)
	second := swingPoint(SwingHigh, 3, 4, 10)

	got, err := NormalizeSwingPoints([]SwingPoint{first, second})
	if err != nil {
		t.Fatalf("NormalizeSwingPoints() error = %v", err)
	}
	if len(got) != 1 || got[0] != first {
		t.Fatalf("equal-price tie should retain earliest point, got %+v", got)
	}
}

func TestNormalizeSwingPointsPreservesOutsideCandleOrdering(t *testing.T) {
	high := swingPoint(SwingHigh, 2, 3, 20)
	low := swingPoint(SwingLow, 2, 3, 5)

	got, err := NormalizeSwingPoints([]SwingPoint{high, low})
	if err != nil {
		t.Fatalf("NormalizeSwingPoints() error = %v", err)
	}
	if len(got) != 2 || got[0] != high || got[1] != low {
		t.Fatalf("outside-candle pair must remain high then low, got %+v", got)
	}
}

func TestNormalizeSwingPointsHandlesEmptyInput(t *testing.T) {
	got, err := NormalizeSwingPoints(nil)
	if err != nil {
		t.Fatalf("NormalizeSwingPoints() error = %v", err)
	}
	if got == nil || len(got) != 0 {
		t.Fatalf("empty input should return an empty non-nil slice, got %#v", got)
	}
}

func TestNormalizeSwingPointsRejectsInvalidSequences(t *testing.T) {
	tests := []struct {
		name   string
		points []SwingPoint
	}{
		{
			name: "unknown type",
			points: []SwingPoint{
				{Type: "peak", PivotIndex: 1, PivotTime: time.Date(2026, 1, 1, 1, 0, 0, 0, time.UTC),
					Price: 10, ConfirmedAtIndex: 2, ConfirmedAt: time.Date(2026, 1, 1, 2, 0, 0, 0, time.UTC)},
			},
		},
		{name: "negative pivot index", points: []SwingPoint{swingPoint(SwingHigh, -1, 0, 10)}},
		{name: "confirmation before pivot", points: []SwingPoint{swingPoint(SwingHigh, 2, 1, 10)}},
		{name: "zero price", points: []SwingPoint{swingPoint(SwingHigh, 1, 2, 0)}},
		{name: "non-finite price", points: []SwingPoint{swingPoint(SwingHigh, 1, 2, math.Inf(1))}},
		{
			name: "out of order",
			points: []SwingPoint{
				swingPoint(SwingHigh, 3, 4, 10),
				swingPoint(SwingLow, 2, 3, 5),
			},
		},
		{
			name: "same index wrong order",
			points: []SwingPoint{
				swingPoint(SwingLow, 2, 3, 5),
				swingPoint(SwingHigh, 2, 3, 20),
			},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if _, err := NormalizeSwingPoints(test.points); err == nil {
				t.Fatal("expected invalid sequence to be rejected")
			}
		})
	}
}
