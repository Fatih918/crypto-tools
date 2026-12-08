package patterns

import (
	"testing"
	"time"
)

func searchFixture() (PatternDefinition, []SwingPoint) {
	base := time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC)
	points := []SwingPoint{
		{Type: SwingHigh, PivotIndex: 1, PivotTime: base.Add(time.Hour), Price: 110, ConfirmedAtIndex: 2, ConfirmedAt: base.Add(2 * time.Hour)},
		{Type: SwingLow, PivotIndex: 3, PivotTime: base.Add(3 * time.Hour), Price: 100, ConfirmedAtIndex: 4, ConfirmedAt: base.Add(4 * time.Hour)},
		{Type: SwingHigh, PivotIndex: 5, PivotTime: base.Add(5 * time.Hour), Price: 108, ConfirmedAtIndex: 6, ConfirmedAt: base.Add(6 * time.Hour)},
		{Type: SwingLow, PivotIndex: 7, PivotTime: base.Add(7 * time.Hour), Price: 99, ConfirmedAtIndex: 8, ConfirmedAt: base.Add(8 * time.Hour)},
		{Type: SwingHigh, PivotIndex: 9, PivotTime: base.Add(9 * time.Hour), Price: 107, ConfirmedAtIndex: 10, ConfirmedAt: base.Add(10 * time.Hour)},
	}
	definition := PatternDefinition{
		ID: "test-reversal", Version: 2,
		SwingTypes: []SwingType{SwingHigh, SwingLow, SwingHigh},
		Legs: []PatternLegConstraint{
			{MinBars: 2, MinAbsPercentChange: 5},
			{MinBars: 2, MinAbsPercentChange: 5},
		},
		Relations: []PatternPriceRelation{
			{ReferencePoint: 0, TargetPoint: 2, MinPercentDifference: -3, MaxPercentDifference: 0},
		},
	}
	return definition, points
}

func TestFindPatternMatchesReturnsOrderedOverlappingWindows(t *testing.T) {
	definition, points := searchFixture()
	matches, err := FindPatternMatches(definition, points)
	if err != nil {
		t.Fatalf("FindPatternMatches() error = %v", err)
	}
	if len(matches) != 2 {
		t.Fatalf("match count = %d, want 2", len(matches))
	}
	for i, wantStart := range []int{0, 2} {
		if matches[i].StartPointIndex != wantStart {
			t.Errorf("match %d start = %d, want %d", i, matches[i].StartPointIndex, wantStart)
		}
		if matches[i].DefinitionID != definition.ID || matches[i].DefinitionVersion != definition.Version {
			t.Errorf("match %d lost definition identity/version: %+v", i, matches[i])
		}
		if err := matches[i].Validate(); err != nil {
			t.Errorf("match %d Validate() error = %v", i, err)
		}
	}
	matches[0].Points[0].Price = 999
	if points[0].Price == 999 {
		t.Fatal("match points alias input sequence")
	}
}

func TestFindPatternMatchesReturnsEmptyWhenNoWindowCanMatch(t *testing.T) {
	definition, points := searchFixture()
	matches, err := FindPatternMatches(definition, points[:2])
	if err != nil {
		t.Fatalf("FindPatternMatches() error = %v", err)
	}
	if len(matches) != 0 {
		t.Fatalf("match count = %d, want 0", len(matches))
	}
}

func TestFindPatternMatchesRejectsUnnormalizedSequence(t *testing.T) {
	definition, points := searchFixture()
	points[2].Type = SwingHigh
	if _, err := FindPatternMatches(definition, points); err == nil {
		t.Fatal("FindPatternMatches() error = nil, want unnormalized sequence error")
	}
}

func TestFindPatternMatchesRejectsOversizedInput(t *testing.T) {
	definition, points := searchFixture()
	oversized := make([]SwingPoint, MaxPatternSearchPoints+1)
	for i := range oversized {
		oversized[i] = points[i%len(points)]
		oversized[i].PivotIndex = i
		oversized[i].PivotTime = time.Date(2026, 12, 2, 0, i, 0, 0, time.UTC)
		oversized[i].ConfirmedAtIndex = i + 1
		oversized[i].ConfirmedAt = oversized[i].PivotTime.Add(time.Minute)
		oversized[i].Type = SwingHigh
		if i%2 == 1 {
			oversized[i].Type = SwingLow
		}
	}
	if _, err := FindPatternMatches(definition, oversized); err == nil {
		t.Fatal("FindPatternMatches() error = nil, want bounded-input error")
	}
}

func TestFindPatternMatchesEmptyInput(t *testing.T) {
	definition, _ := searchFixture()
	matches, err := FindPatternMatches(definition, nil)
	if err != nil {
		t.Fatalf("FindPatternMatches() error = %v", err)
	}
	if len(matches) != 0 {
		t.Fatalf("match count = %d, want 0", len(matches))
	}
}
