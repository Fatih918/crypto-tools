package patterns

import (
	"testing"
	"time"
)

func candidateFixture() (PatternDefinition, []SwingPoint) {
	base := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	points := []SwingPoint{
		{Type: SwingHigh, PivotIndex: 1, PivotTime: base.Add(time.Hour), Price: 110, ConfirmedAtIndex: 2, ConfirmedAt: base.Add(2 * time.Hour)},
		{Type: SwingLow, PivotIndex: 3, PivotTime: base.Add(3 * time.Hour), Price: 100, ConfirmedAtIndex: 4, ConfirmedAt: base.Add(4 * time.Hour)},
		{Type: SwingHigh, PivotIndex: 5, PivotTime: base.Add(5 * time.Hour), Price: 108, ConfirmedAtIndex: 6, ConfirmedAt: base.Add(6 * time.Hour)},
	}
	definition := PatternDefinition{
		ID: "test-reversal", Version: 1,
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

func TestNewPatternCandidate(t *testing.T) {
	definition, points := candidateFixture()
	candidate, err := NewPatternCandidate("candidate-1", definition, points)
	if err != nil {
		t.Fatalf("NewPatternCandidate() error = %v", err)
	}
	if candidate.Status != CandidatePending {
		t.Fatalf("status = %q, want %q", candidate.Status, CandidatePending)
	}
	if !candidate.DetectedAt.Equal(points[2].ConfirmedAt) {
		t.Fatalf("detected at = %s, want final confirmation %s", candidate.DetectedAt, points[2].ConfirmedAt)
	}
	points[0].Price = 999
	if candidate.Points[0].Price == 999 {
		t.Fatal("candidate points alias caller input")
	}
	if err := candidate.Validate(); err != nil {
		t.Fatalf("candidate.Validate() error = %v", err)
	}
}

func TestNewPatternCandidateRejectsNonMatch(t *testing.T) {
	definition, points := candidateFixture()
	points[2].Price = 120
	if _, err := NewPatternCandidate("candidate-1", definition, points); err == nil {
		t.Fatal("NewPatternCandidate() error = nil, want non-match error")
	}
}

func TestNewPatternCandidateRejectsMissingID(t *testing.T) {
	definition, points := candidateFixture()
	if _, err := NewPatternCandidate(" ", definition, points); err == nil {
		t.Fatal("NewPatternCandidate() error = nil, want missing ID error")
	}
}

func TestTransitionPatternCandidate(t *testing.T) {
	definition, points := candidateFixture()
	candidate, err := NewPatternCandidate("candidate-1", definition, points)
	if err != nil {
		t.Fatalf("NewPatternCandidate() error = %v", err)
	}
	resolvedAt := candidate.DetectedAt.Add(time.Hour)
	confirmed, err := TransitionPatternCandidate(candidate, CandidateConfirmed, resolvedAt, "confirmation rule satisfied")
	if err != nil {
		t.Fatalf("TransitionPatternCandidate() error = %v", err)
	}
	if confirmed.Status != CandidateConfirmed || confirmed.ResolvedAt == nil || !confirmed.ResolvedAt.Equal(resolvedAt) {
		t.Fatalf("unexpected confirmed candidate: %+v", confirmed)
	}
	if candidate.Status != CandidatePending || candidate.ResolvedAt != nil {
		t.Fatal("transition mutated the original candidate")
	}
	if err := confirmed.Validate(); err != nil {
		t.Fatalf("confirmed.Validate() error = %v", err)
	}
}

func TestTransitionPatternCandidateInvalidation(t *testing.T) {
	definition, points := candidateFixture()
	candidate, err := NewPatternCandidate("candidate-1", definition, points)
	if err != nil {
		t.Fatalf("NewPatternCandidate() error = %v", err)
	}
	invalidated, err := TransitionPatternCandidate(candidate, CandidateInvalidated, candidate.DetectedAt, "invalidation rule satisfied")
	if err != nil {
		t.Fatalf("TransitionPatternCandidate() error = %v", err)
	}
	if invalidated.Status != CandidateInvalidated {
		t.Fatalf("status = %q, want %q", invalidated.Status, CandidateInvalidated)
	}
}

func TestTransitionPatternCandidateRejectsInvalidTransitions(t *testing.T) {
	definition, points := candidateFixture()
	candidate, err := NewPatternCandidate("candidate-1", definition, points)
	if err != nil {
		t.Fatalf("NewPatternCandidate() error = %v", err)
	}
	tests := []struct {
		name   string
		target CandidateStatus
		at     time.Time
		reason string
	}{
		{name: "unsupported target", target: CandidatePending, at: candidate.DetectedAt, reason: "reason"},
		{name: "before detection", target: CandidateConfirmed, at: candidate.DetectedAt.Add(-time.Second), reason: "reason"},
		{name: "missing reason", target: CandidateInvalidated, at: candidate.DetectedAt, reason: " "},
		{name: "non UTC time", target: CandidateConfirmed, at: time.Date(2026, 12, 1, 7, 0, 0, 0, time.FixedZone("UTC+7", 7*60*60)), reason: "reason"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if _, err := TransitionPatternCandidate(candidate, test.target, test.at, test.reason); err == nil {
				t.Fatal("TransitionPatternCandidate() error = nil, want validation error")
			}
		})
	}
}

func TestTransitionPatternCandidateRejectsTerminalTransition(t *testing.T) {
	definition, points := candidateFixture()
	candidate, err := NewPatternCandidate("candidate-1", definition, points)
	if err != nil {
		t.Fatalf("NewPatternCandidate() error = %v", err)
	}
	confirmed, err := TransitionPatternCandidate(candidate, CandidateConfirmed, candidate.DetectedAt, "confirmed")
	if err != nil {
		t.Fatalf("first transition error = %v", err)
	}
	if _, err := TransitionPatternCandidate(confirmed, CandidateInvalidated, confirmed.DetectedAt.Add(time.Hour), "invalidated"); err == nil {
		t.Fatal("terminal transition error = nil, want error")
	}
}
