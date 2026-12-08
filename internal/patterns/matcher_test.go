package patterns

import (
	"math"
	"testing"
	"time"
)

func matcherPoints() []SwingPoint {
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	prices := []float64{100, 90, 110, 95, 102}
	types := []SwingType{SwingHigh, SwingLow, SwingHigh, SwingLow, SwingHigh}
	points := make([]SwingPoint, len(prices))
	for i := range prices {
		points[i] = SwingPoint{
			Type: types[i], PivotIndex: i * 5, PivotTime: base.Add(time.Duration(i*5) * time.Hour),
			Price: prices[i], ConfirmedAtIndex: i*5 + 2,
			ConfirmedAt: base.Add(time.Duration(i*5+2) * time.Hour),
		}
	}
	return points
}

func TestMatchPatternDefinitionMatchesWithinInclusiveBounds(t *testing.T) {
	definition := validPatternDefinition()
	matched, err := MatchPatternDefinition(definition, matcherPoints())
	if err != nil {
		t.Fatalf("MatchPatternDefinition() error = %v", err)
	}
	if !matched {
		t.Fatal("MatchPatternDefinition() = false, want true")
	}
}

func TestMatchPatternDefinitionRejectsNonMatchingShape(t *testing.T) {
	definition := validPatternDefinition()
	points := matcherPoints()
	points[2].Type = SwingLow
	matched, err := MatchPatternDefinition(definition, points)
	if err != nil {
		t.Fatalf("MatchPatternDefinition() error = %v", err)
	}
	if matched {
		t.Fatal("MatchPatternDefinition() = true, want false")
	}
}

func TestMatchPatternDefinitionRejectsLegBounds(t *testing.T) {
	definition := validPatternDefinition()
	minBars := 6
	definition.Legs[0].MinBars = minBars
	matched, err := MatchPatternDefinition(definition, matcherPoints())
	if err != nil {
		t.Fatalf("MatchPatternDefinition() error = %v", err)
	}
	if matched {
		t.Fatal("MatchPatternDefinition() = true, want false for short leg")
	}
}

func TestMatchPatternDefinitionRejectsPriceRelation(t *testing.T) {
	definition := validPatternDefinition()
	definition.Relations[1].MinPercentDifference = 3
	definition.Relations[1].MaxPercentDifference = 4
	matched, err := MatchPatternDefinition(definition, matcherPoints())
	if err != nil {
		t.Fatalf("MatchPatternDefinition() error = %v", err)
	}
	if matched {
		t.Fatal("MatchPatternDefinition() = true, want false for price relation")
	}
}

func TestMatchPatternDefinitionRequiresExactWindowLength(t *testing.T) {
	definition := validPatternDefinition()
	points := append(matcherPoints(), matcherPoints()[0])
	matched, err := MatchPatternDefinition(definition, points)
	if err != nil {
		t.Fatalf("MatchPatternDefinition() error = %v", err)
	}
	if matched {
		t.Fatal("MatchPatternDefinition() = true, want false for extra points")
	}
}

func TestMatchPatternDefinitionRejectsInvalidDefinition(t *testing.T) {
	definition := validPatternDefinition()
	definition.Version = 0
	if _, err := MatchPatternDefinition(definition, matcherPoints()); err == nil {
		t.Fatal("MatchPatternDefinition() error = nil, want validation error")
	}
}

func TestMatchPatternDefinitionRejectsInvalidSwingMetadata(t *testing.T) {
	points := matcherPoints()
	points[2].Price = math.NaN()
	if _, err := MatchPatternDefinition(validPatternDefinition(), points); err == nil {
		t.Fatal("MatchPatternDefinition() error = nil, want invalid swing error")
	}
}

func TestMatchPatternDefinitionSupportsOutsideCandleZeroDurationLeg(t *testing.T) {
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	points := []SwingPoint{
		{Type: SwingHigh, PivotIndex: 4, PivotTime: base, Price: 110, ConfirmedAtIndex: 6, ConfirmedAt: base.Add(2 * time.Hour)},
		{Type: SwingLow, PivotIndex: 4, PivotTime: base, Price: 90, ConfirmedAtIndex: 6, ConfirmedAt: base.Add(2 * time.Hour)},
	}
	definition := PatternDefinition{
		ID: "outside-pair", Version: 1,
		SwingTypes: []SwingType{SwingHigh, SwingLow},
		Legs:       []PatternLegConstraint{{MinBars: 0, MinAbsPercentChange: 0}},
	}
	matched, err := MatchPatternDefinition(definition, points)
	if err != nil {
		t.Fatalf("MatchPatternDefinition() error = %v", err)
	}
	if !matched {
		t.Fatal("MatchPatternDefinition() = false, want true")
	}
}
