package patterns

import (
	"math"
	"testing"
)

func validPatternDefinition() PatternDefinition {
	maxBars := 20
	maxMove := 12.5
	return PatternDefinition{
		ID: "head-and-shoulders", Version: 1,
		SwingTypes: []SwingType{SwingHigh, SwingLow, SwingHigh, SwingLow, SwingHigh},
		Legs: []PatternLegConstraint{
			{MinBars: 2, MaxBars: &maxBars, MinAbsPercentChange: 1, MaxAbsPercentChange: &maxMove},
			{MinBars: 2, MinAbsPercentChange: 1},
			{MinBars: 2, MinAbsPercentChange: 1},
			{MinBars: 2, MinAbsPercentChange: 1},
		},
		Relations: []PatternPriceRelation{
			{ReferencePoint: 0, TargetPoint: 2, MinPercentDifference: 0, MaxPercentDifference: 10},
			{ReferencePoint: 0, TargetPoint: 4, MinPercentDifference: -2, MaxPercentDifference: 2},
		},
	}
}

func TestPatternDefinitionValidate(t *testing.T) {
	if err := validPatternDefinition().Validate(); err != nil {
		t.Fatalf("Validate() error = %v", err)
	}
}

func TestPatternDefinitionValidateRejectsInvalidStructure(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*PatternDefinition)
	}{
		{"missing ID", func(d *PatternDefinition) { d.ID = "  " }},
		{"non-positive version", func(d *PatternDefinition) { d.Version = 0 }},
		{"too few points", func(d *PatternDefinition) { d.SwingTypes = []SwingType{SwingHigh}; d.Legs = nil }},
		{"invalid swing type", func(d *PatternDefinition) { d.SwingTypes[2] = "middle" }},
		{"non-alternating swing types", func(d *PatternDefinition) { d.SwingTypes[2] = SwingLow }},
		{"wrong leg count", func(d *PatternDefinition) { d.Legs = d.Legs[:2] }},
		{"negative minimum bars", func(d *PatternDefinition) { d.Legs[0].MinBars = -1 }},
		{"max bars below minimum", func(d *PatternDefinition) { v := 1; d.Legs[0].MaxBars = &v }},
		{"negative minimum movement", func(d *PatternDefinition) { d.Legs[0].MinAbsPercentChange = -1 }},
		{"non-finite minimum movement", func(d *PatternDefinition) { d.Legs[0].MinAbsPercentChange = math.Inf(1) }},
		{"max movement below minimum", func(d *PatternDefinition) { v := 0.5; d.Legs[0].MaxAbsPercentChange = &v }},
		{"relation index out of range", func(d *PatternDefinition) { d.Relations[0].TargetPoint = 9 }},
		{"relation same point", func(d *PatternDefinition) { d.Relations[0].TargetPoint = d.Relations[0].ReferencePoint }},
		{"relation inverted bounds", func(d *PatternDefinition) { d.Relations[0].MinPercentDifference = 11 }},
		{"relation non-finite bound", func(d *PatternDefinition) { d.Relations[0].MaxPercentDifference = math.NaN() }},
		{"duplicate relation", func(d *PatternDefinition) { d.Relations = append(d.Relations, d.Relations[0]) }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			definition := validPatternDefinition()
			tt.mutate(&definition)
			if err := definition.Validate(); err == nil {
				t.Fatal("Validate() error = nil, want validation error")
			}
		})
	}
}

func TestPatternDefinitionAllowsOpenUpperBounds(t *testing.T) {
	definition := validPatternDefinition()
	for i := range definition.Legs {
		definition.Legs[i].MaxBars = nil
		definition.Legs[i].MaxAbsPercentChange = nil
	}
	if err := definition.Validate(); err != nil {
		t.Fatalf("Validate() with open upper bounds error = %v", err)
	}
}
