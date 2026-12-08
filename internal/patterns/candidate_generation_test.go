package patterns

import (
	"testing"
)

func TestNewPatternCandidatesPreservesSearchOrderAndIdentity(t *testing.T) {
	definition, points := searchFixture()
	matches, err := FindPatternMatches(definition, points)
	if err != nil {
		t.Fatalf("FindPatternMatches() error = %v", err)
	}

	candidates, err := NewPatternCandidates(definition, matches, []string{"candidate-1", "candidate-2"})
	if err != nil {
		t.Fatalf("NewPatternCandidates() error = %v", err)
	}
	if len(candidates) != 2 {
		t.Fatalf("candidate count = %d, want 2", len(candidates))
	}
	for i, wantID := range []string{"candidate-1", "candidate-2"} {
		if candidates[i].ID != wantID {
			t.Errorf("candidate %d ID = %q, want %q", i, candidates[i].ID, wantID)
		}
		if candidates[i].DefinitionID != definition.ID || candidates[i].DefinitionVersion != definition.Version {
			t.Errorf("candidate %d lost definition identity/version: %+v", i, candidates[i])
		}
		if candidates[i].Status != CandidatePending {
			t.Errorf("candidate %d status = %q, want %q", i, candidates[i].Status, CandidatePending)
		}
		if !candidates[i].DetectedAt.Equal(matches[i].Points[len(matches[i].Points)-1].ConfirmedAt) {
			t.Errorf("candidate %d detection time does not use final confirmation", i)
		}
		if err := candidates[i].Validate(); err != nil {
			t.Errorf("candidate %d Validate() error = %v", i, err)
		}
	}
}

func TestNewPatternCandidatesRejectsIDCountMismatch(t *testing.T) {
	definition, points := searchFixture()
	matches, err := FindPatternMatches(definition, points)
	if err != nil {
		t.Fatalf("FindPatternMatches() error = %v", err)
	}
	if _, err := NewPatternCandidates(definition, matches, []string{"only-one"}); err == nil {
		t.Fatal("NewPatternCandidates() error = nil, want ID count error")
	}
}

func TestNewPatternCandidatesRejectsDuplicateIDs(t *testing.T) {
	definition, points := searchFixture()
	matches, err := FindPatternMatches(definition, points)
	if err != nil {
		t.Fatalf("FindPatternMatches() error = %v", err)
	}
	if _, err := NewPatternCandidates(definition, matches, []string{"same", "same"}); err == nil {
		t.Fatal("NewPatternCandidates() error = nil, want duplicate ID error")
	}
}

func TestNewPatternCandidatesRejectsDefinitionMismatch(t *testing.T) {
	definition, points := searchFixture()
	matches, err := FindPatternMatches(definition, points)
	if err != nil {
		t.Fatalf("FindPatternMatches() error = %v", err)
	}
	matches[0].DefinitionVersion++
	if _, err := NewPatternCandidates(definition, matches, []string{"candidate-1", "candidate-2"}); err == nil {
		t.Fatal("NewPatternCandidates() error = nil, want definition mismatch error")
	}
}

func TestNewPatternCandidatesRejectsUnorderedMatches(t *testing.T) {
	definition, points := searchFixture()
	matches, err := FindPatternMatches(definition, points)
	if err != nil {
		t.Fatalf("FindPatternMatches() error = %v", err)
	}
	matches[0], matches[1] = matches[1], matches[0]
	if _, err := NewPatternCandidates(definition, matches, []string{"candidate-1", "candidate-2"}); err == nil {
		t.Fatal("NewPatternCandidates() error = nil, want ordering error")
	}
}

func TestNewPatternCandidatesRejectsGeometryThatNoLongerMatches(t *testing.T) {
	definition, points := searchFixture()
	matches, err := FindPatternMatches(definition, points)
	if err != nil {
		t.Fatalf("FindPatternMatches() error = %v", err)
	}
	matches[0].Points[2].Price = 120
	if _, err := NewPatternCandidates(definition, matches, []string{"candidate-1", "candidate-2"}); err == nil {
		t.Fatal("NewPatternCandidates() error = nil, want geometric mismatch error")
	}
}

func TestNewPatternCandidatesEmptyResults(t *testing.T) {
	definition, _ := searchFixture()
	candidates, err := NewPatternCandidates(definition, nil, nil)
	if err != nil {
		t.Fatalf("NewPatternCandidates() error = %v", err)
	}
	if len(candidates) != 0 {
		t.Fatalf("candidate count = %d, want 0", len(candidates))
	}
}
