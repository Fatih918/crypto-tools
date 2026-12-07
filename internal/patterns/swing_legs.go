package patterns

import (
	"fmt"
	"math"
	"time"
)

// SwingDirection describes movement from one pivot to the next.
type SwingDirection string

const (
	SwingUp   SwingDirection = "up"
	SwingDown SwingDirection = "down"
)

// SwingLeg is a measured movement between adjacent normalized swing points.
// PriceChange and PercentChange are signed from the start point to the end.
type SwingLeg struct {
	FromIndex     int
	ToIndex       int
	FromTime      time.Time
	ToTime        time.Time
	Direction     SwingDirection
	StartPrice    float64
	EndPrice      float64
	PriceChange   float64
	PercentChange float64
	Bars          int
	Elapsed       time.Duration
}

// MeasureSwingLegs derives deterministic movement measurements from an
// ordered, normalized swing sequence. It does not filter or score legs.
func MeasureSwingLegs(points []SwingPoint) ([]SwingLeg, error) {
	if len(points) == 0 {
		return []SwingLeg{}, nil
	}
	if err := validateSwingPointSequence(points); err != nil {
		return nil, err
	}

	legs := make([]SwingLeg, 0, len(points)-1)
	for i := 1; i < len(points); i++ {
		from, to := points[i-1], points[i]
		if from.Type == to.Type {
			return nil, fmt.Errorf("swing points %d and %d: sequence must be normalized and alternate types", i-1, i)
		}

		change := to.Price - from.Price
		percent := change / from.Price * 100
		if math.IsNaN(change) || math.IsInf(change, 0) ||
			math.IsNaN(percent) || math.IsInf(percent, 0) {
			return nil, fmt.Errorf("swing leg %d: movement calculation is not finite", i-1)
		}

		direction := SwingUp
		if to.Type == SwingLow {
			direction = SwingDown
		}
		legs = append(legs, SwingLeg{
			FromIndex: from.PivotIndex, ToIndex: to.PivotIndex,
			FromTime: from.PivotTime, ToTime: to.PivotTime,
			Direction: direction, StartPrice: from.Price, EndPrice: to.Price,
			PriceChange: change, PercentChange: percent,
			Bars:    to.PivotIndex - from.PivotIndex,
			Elapsed: to.PivotTime.Sub(from.PivotTime),
		})
	}
	return legs, nil
}
