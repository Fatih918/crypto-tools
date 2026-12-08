package patterns

import (
	"fmt"
	"math"
)

// MatchPatternDefinition evaluates one exact-length normalized swing window
// against a declarative pattern definition. A non-match is returned as false;
// malformed definitions or swing sequences return an error.
func MatchPatternDefinition(definition PatternDefinition, points []SwingPoint) (bool, error) {
	if err := definition.Validate(); err != nil {
		return false, fmt.Errorf("validate pattern definition: %w", err)
	}
	if len(points) != len(definition.SwingTypes) {
		return false, nil
	}
	if err := validateSwingPointSequence(points); err != nil {
		return false, fmt.Errorf("validate swing points: %w", err)
	}
	for i, point := range points {
		if point.Type != definition.SwingTypes[i] {
			return false, nil
		}
	}

	legs, err := MeasureSwingLegs(points)
	if err != nil {
		return false, fmt.Errorf("measure swing legs: %w", err)
	}
	if len(legs) != len(definition.Legs) {
		return false, fmt.Errorf("measured leg count %d does not match definition count %d", len(legs), len(definition.Legs))
	}
	for i, leg := range legs {
		constraint := definition.Legs[i]
		absPercent := math.Abs(leg.PercentChange)
		if leg.Bars < constraint.MinBars ||
			(constraint.MaxBars != nil && leg.Bars > *constraint.MaxBars) ||
			absPercent < constraint.MinAbsPercentChange ||
			(constraint.MaxAbsPercentChange != nil && absPercent > *constraint.MaxAbsPercentChange) {
			return false, nil
		}
	}

	for i, relation := range definition.Relations {
		reference := points[relation.ReferencePoint].Price
		target := points[relation.TargetPoint].Price
		difference := (target - reference) / reference * 100
		if math.IsNaN(difference) || math.IsInf(difference, 0) {
			return false, fmt.Errorf("price relation %d: percentage difference is not finite", i)
		}
		if difference < relation.MinPercentDifference || difference > relation.MaxPercentDifference {
			return false, nil
		}
	}
	return true, nil
}
