package patterns

import (
	"errors"
	"fmt"
)

// MaxPatternSearchPoints bounds the amount of in-memory swing data scanned
// by one deterministic search call.
const MaxPatternSearchPoints = 10000

// PatternMatch identifies one exact contiguous window that satisfies a
// versioned geometric definition. Point indexes refer to the supplied input
// slice; pivot indexes refer to the originating candle sequence.
type PatternMatch struct {
	DefinitionID      string       `json:"definition_id"`
	DefinitionVersion int          `json:"definition_version"`
	StartPointIndex   int          `json:"start_point_index"`
	EndPointIndex     int          `json:"end_point_index"`
	StartPivotIndex   int          `json:"start_pivot_index"`
	EndPivotIndex     int          `json:"end_pivot_index"`
	Points            []SwingPoint `json:"points"`
}

// FindPatternMatches scans every contiguous exact-length window in an
// already-normalized swing sequence. Results are ordered by ascending input
// offset. Overlapping matches are retained. The caller controls any later
// candidate identity/lifecycle decisions.
func FindPatternMatches(definition PatternDefinition, points []SwingPoint) ([]PatternMatch, error) {
	if err := definition.Validate(); err != nil {
		return nil, fmt.Errorf("validate pattern definition: %w", err)
	}
	if len(points) > MaxPatternSearchPoints {
		return nil, fmt.Errorf("swing point count %d exceeds search limit %d", len(points), MaxPatternSearchPoints)
	}
	if len(points) == 0 {
		return []PatternMatch{}, nil
	}
	if err := validateSwingPointSequence(points); err != nil {
		return nil, fmt.Errorf("validate swing points: %w", err)
	}
	if len(points) < 2 {
		return []PatternMatch{}, nil
	}
	if _, err := MeasureSwingLegs(points); err != nil {
		return nil, fmt.Errorf("require normalized swing sequence: %w", err)
	}
	windowSize := len(definition.SwingTypes)
	if len(points) < windowSize {
		return []PatternMatch{}, nil
	}

	matches := make([]PatternMatch, 0)
	for start := 0; start+windowSize <= len(points); start++ {
		end := start + windowSize
		window := points[start:end]
		matched, err := MatchPatternDefinition(definition, window)
		if err != nil {
			return nil, fmt.Errorf("match swing window [%d:%d]: %w", start, end, err)
		}
		if !matched {
			continue
		}
		matches = append(matches, PatternMatch{
			DefinitionID: definition.ID, DefinitionVersion: definition.Version,
			StartPointIndex: start, EndPointIndex: end - 1,
			StartPivotIndex: window[0].PivotIndex, EndPivotIndex: window[len(window)-1].PivotIndex,
			Points: cloneSwingPoints(window),
		})
	}
	return matches, nil
}

// Validate checks that a match has a coherent identity, contiguous input
// offsets, and a valid normalized window. It intentionally does not re-run
// geometric matching because the originating definition may not be present.
func (match PatternMatch) Validate() error {
	if match.DefinitionID == "" {
		return errors.New("match definition ID is required")
	}
	if match.DefinitionVersion <= 0 {
		return errors.New("match definition version must be positive")
	}
	if match.StartPointIndex < 0 || match.EndPointIndex < match.StartPointIndex {
		return errors.New("match point indexes are invalid")
	}
	if len(match.Points) < 2 || match.EndPointIndex-match.StartPointIndex+1 != len(match.Points) {
		return errors.New("match point indexes must describe the complete window")
	}
	if err := validateSwingPointSequence(match.Points); err != nil {
		return fmt.Errorf("validate match points: %w", err)
	}
	if _, err := MeasureSwingLegs(match.Points); err != nil {
		return fmt.Errorf("validate normalized match points: %w", err)
	}
	if match.StartPivotIndex != match.Points[0].PivotIndex ||
		match.EndPivotIndex != match.Points[len(match.Points)-1].PivotIndex {
		return errors.New("match pivot indexes do not match window endpoints")
	}
	return nil
}
