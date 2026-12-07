package patterns

import (
	"errors"
	"fmt"
	"math"
)

// NormalizeSwingPoints reduces consecutive same-type pivots to one
// representative point, keeping the more extreme pivot. Equal-price ties
// retain the earlier point. Opposite-type points are never reordered.
func NormalizeSwingPoints(points []SwingPoint) ([]SwingPoint, error) {
	if len(points) == 0 {
		return []SwingPoint{}, nil
	}
	if err := validateSwingPointSequence(points); err != nil {
		return nil, err
	}

	normalized := make([]SwingPoint, 0, len(points))
	for _, point := range points {
		if len(normalized) == 0 || normalized[len(normalized)-1].Type != point.Type {
			normalized = append(normalized, point)
			continue
		}

		last := &normalized[len(normalized)-1]
		if isMoreExtreme(point, *last) {
			*last = point
		}
	}
	return normalized, nil
}

func validateSwingPointSequence(points []SwingPoint) error {
	for i, point := range points {
		if point.Type != SwingHigh && point.Type != SwingLow {
			return fmt.Errorf("swing point %d: type must be high or low", i)
		}
		if point.PivotIndex < 0 {
			return fmt.Errorf("swing point %d: pivot index must not be negative", i)
		}
		if point.ConfirmedAtIndex < point.PivotIndex {
			return fmt.Errorf("swing point %d: confirmation index precedes pivot index", i)
		}
		if point.PivotTime.IsZero() || point.ConfirmedAt.IsZero() {
			return fmt.Errorf("swing point %d: pivot and confirmation timestamps are required", i)
		}
		if _, offset := point.PivotTime.Zone(); offset != 0 {
			return fmt.Errorf("swing point %d: pivot timestamp must be UTC", i)
		}
		if _, offset := point.ConfirmedAt.Zone(); offset != 0 {
			return fmt.Errorf("swing point %d: confirmation timestamp must be UTC", i)
		}
		if !finitePositive(point.Price) {
			return fmt.Errorf("swing point %d: price must be finite and positive", i)
		}
		if !point.ConfirmedAt.After(point.PivotTime) {
			return fmt.Errorf("swing point %d: confirmation timestamp must follow pivot timestamp", i)
		}
		if i == 0 {
			continue
		}

		previous := points[i-1]
		if point.PivotIndex < previous.PivotIndex || point.PivotTime.Before(previous.PivotTime) {
			return fmt.Errorf("swing point %d: points must be ordered by pivot index and timestamp", i)
		}
		if point.ConfirmedAtIndex < previous.ConfirmedAtIndex || point.ConfirmedAt.Before(previous.ConfirmedAt) {
			return fmt.Errorf("swing point %d: confirmation metadata must be non-decreasing", i)
		}
		if point.PivotIndex == previous.PivotIndex {
			if previous.Type != SwingHigh || point.Type != SwingLow {
				return fmt.Errorf("swing point %d: same-index outside-candle points must be high then low", i)
			}
			if !point.PivotTime.Equal(previous.PivotTime) ||
				point.ConfirmedAtIndex != previous.ConfirmedAtIndex ||
				!point.ConfirmedAt.Equal(previous.ConfirmedAt) {
				return fmt.Errorf("swing point %d: same-index points must share pivot and confirmation metadata", i)
			}
		} else if point.PivotIndex <= previous.PivotIndex || !point.PivotTime.After(previous.PivotTime) {
			return fmt.Errorf("swing point %d: distinct pivots must increase in index and timestamp", i)
		}
	}
	return nil
}

func isMoreExtreme(candidate, current SwingPoint) bool {
	if candidate.Type == SwingHigh {
		return candidate.Price > current.Price
	}
	return candidate.Price < current.Price
}

func finitePositive(value float64) bool {
	return !math.IsNaN(value) && !math.IsInf(value, 0) && value > 0
}
