package patterns

import (
	"errors"
	"fmt"
	"math"
	"strings"
)

// PatternDefinition is a versioned, declarative geometric pattern shape.
// It describes required swing types and optional constraints; it does not
// perform matching or assign confidence.
type PatternDefinition struct {
	ID         string                 `json:"id"`
	Version    int                    `json:"version"`
	SwingTypes []SwingType            `json:"swing_types"`
	Legs       []PatternLegConstraint `json:"legs"`
	Relations  []PatternPriceRelation `json:"relations,omitempty"`
}

// PatternLegConstraint bounds one movement between adjacent swing points.
// A nil MaxBars or MaxAbsPercentChange means that the upper bound is open.
type PatternLegConstraint struct {
	MinBars             int      `json:"min_bars"`
	MaxBars             *int     `json:"max_bars,omitempty"`
	MinAbsPercentChange float64  `json:"min_abs_percent_change"`
	MaxAbsPercentChange *float64 `json:"max_abs_percent_change,omitempty"`
}

// PatternPriceRelation constrains the signed percentage difference between
// two selected swing prices: (target-reference)/reference*100.
type PatternPriceRelation struct {
	ReferencePoint       int     `json:"reference_point"`
	TargetPoint          int     `json:"target_point"`
	MinPercentDifference float64 `json:"min_percent_difference"`
	MaxPercentDifference float64 `json:"max_percent_difference"`
}

// Validate checks a pattern definition's structure and numeric bounds.
func (definition PatternDefinition) Validate() error {
	if strings.TrimSpace(definition.ID) == "" {
		return errors.New("pattern definition ID is required")
	}
	if definition.Version <= 0 {
		return errors.New("pattern definition version must be positive")
	}
	if len(definition.SwingTypes) < 2 {
		return errors.New("pattern definition requires at least two swing types")
	}
	if len(definition.Legs) != len(definition.SwingTypes)-1 {
		return errors.New("pattern definition must provide one leg constraint per adjacent swing pair")
	}
	for i, swingType := range definition.SwingTypes {
		if swingType != SwingHigh && swingType != SwingLow {
			return fmt.Errorf("swing type %d must be high or low", i)
		}
		if i > 0 && swingType == definition.SwingTypes[i-1] {
			return fmt.Errorf("swing type %d must alternate from the previous point", i)
		}
	}
	for i, leg := range definition.Legs {
		if leg.MinBars < 0 {
			return fmt.Errorf("leg constraint %d: min bars must not be negative", i)
		}
		if leg.MaxBars != nil && (*leg.MaxBars < 0 || *leg.MaxBars < leg.MinBars) {
			return fmt.Errorf("leg constraint %d: max bars must be nil or at least min bars", i)
		}
		if !finiteNonNegative(leg.MinAbsPercentChange) {
			return fmt.Errorf("leg constraint %d: min absolute percentage change must be finite and non-negative", i)
		}
		if leg.MaxAbsPercentChange != nil &&
			(!finiteNonNegative(*leg.MaxAbsPercentChange) || *leg.MaxAbsPercentChange < leg.MinAbsPercentChange) {
			return fmt.Errorf("leg constraint %d: max absolute percentage change must be nil or at least min", i)
		}
	}
	seenRelations := make(map[[2]int]struct{}, len(definition.Relations))
	for i, relation := range definition.Relations {
		if relation.ReferencePoint < 0 || relation.ReferencePoint >= len(definition.SwingTypes) ||
			relation.TargetPoint < 0 || relation.TargetPoint >= len(definition.SwingTypes) {
			return fmt.Errorf("price relation %d: point index is out of range", i)
		}
		if relation.ReferencePoint == relation.TargetPoint {
			return fmt.Errorf("price relation %d: reference and target points must differ", i)
		}
		if math.IsNaN(relation.MinPercentDifference) || math.IsInf(relation.MinPercentDifference, 0) ||
			math.IsNaN(relation.MaxPercentDifference) || math.IsInf(relation.MaxPercentDifference, 0) ||
			relation.MinPercentDifference > relation.MaxPercentDifference {
			return fmt.Errorf("price relation %d: percentage bounds must be finite and min must not exceed max", i)
		}
		key := [2]int{relation.ReferencePoint, relation.TargetPoint}
		if _, exists := seenRelations[key]; exists {
			return fmt.Errorf("price relation %d: duplicate reference/target pair", i)
		}
		seenRelations[key] = struct{}{}
	}
	return nil
}

func finiteNonNegative(value float64) bool {
	return !math.IsNaN(value) && !math.IsInf(value, 0) && value >= 0
}
