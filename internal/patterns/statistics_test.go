package patterns

import (
	"testing"
	"time"
)

func TestSummarizePatternCandidatesAggregatesLifecycleCounts(t *testing.T) {
	definition, points := candidateFixture()
	pending, err := NewPatternCandidate("candidate-pending", definition, points)
	if err != nil {
		t.Fatalf("NewPatternCandidate() error = %v", err)
	}
	confirmed, err := NewPatternCandidate("candidate-confirmed", definition, points)
	if err != nil {
		t.Fatalf("NewPatternCandidate() error = %v", err)
	}
	confirmed, err = TransitionPatternCandidate(confirmed, CandidateConfirmed, confirmed.DetectedAt, "rule satisfied")
	if err != nil {
		t.Fatalf("TransitionPatternCandidate(confirmed) error = %v", err)
	}
	invalidated, err := NewPatternCandidate("candidate-invalidated", definition, points)
	if err != nil {
		t.Fatalf("NewPatternCandidate() error = %v", err)
	}
	invalidated, err = TransitionPatternCandidate(invalidated, CandidateInvalidated, invalidated.DetectedAt, "rule failed")
	if err != nil {
		t.Fatalf("TransitionPatternCandidate(invalidated) error = %v", err)
	}

	stats, err := SummarizePatternCandidates([]PatternCandidate{pending, confirmed, invalidated})
	if err != nil {
		t.Fatalf("SummarizePatternCandidates() error = %v", err)
	}
	if len(stats) != 1 {
		t.Fatalf("statistics groups = %d, want 1", len(stats))
	}
	got := stats[0]
	if got.DefinitionID != definition.ID || got.DefinitionVersion != definition.Version {
		t.Fatalf("definition identity = %s@%d, want %s@%d", got.DefinitionID, got.DefinitionVersion, definition.ID, definition.Version)
	}
	if got.Total != 3 || got.Pending != 1 || got.Confirmed != 1 || got.Invalidated != 1 {
		t.Fatalf("unexpected lifecycle counts: %+v", got)
	}
	if !got.FirstDetectedAt.Equal(pending.DetectedAt) || !got.LastDetectedAt.Equal(pending.DetectedAt) {
		t.Fatalf("unexpected detection time range: %+v", got)
	}
}

func TestSummarizePatternCandidatesSeparatesVersionsAndSorts(t *testing.T) {
	definition, points := candidateFixture()
	v1, err := NewPatternCandidate("candidate-v1", definition, points)
	if err != nil {
		t.Fatalf("NewPatternCandidate(v1) error = %v", err)
	}
	v2 := v1
	v2.ID = "candidate-v2"
	v2.DefinitionID = "another-pattern"
	v2.DefinitionVersion = 1
	v3 := v1
	v3.ID = "candidate-v3"
	v3.DefinitionVersion = 2

	stats, err := SummarizePatternCandidates([]PatternCandidate{v3, v1, v2})
	if err != nil {
		t.Fatalf("SummarizePatternCandidates() error = %v", err)
	}
	if len(stats) != 3 {
		t.Fatalf("statistics groups = %d, want 3", len(stats))
	}
	want := []struct {
		id      string
		version int
	}{
		{id: "another-pattern", version: 1},
		{id: definition.ID, version: 1},
		{id: definition.ID, version: 2},
	}
	for i := range want {
		if stats[i].DefinitionID != want[i].id || stats[i].DefinitionVersion != want[i].version {
			t.Errorf("statistics[%d] = %s@%d, want %s@%d", i, stats[i].DefinitionID, stats[i].DefinitionVersion, want[i].id, want[i].version)
		}
	}
}

func TestSummarizePatternCandidatesTracksDetectionTimeRange(t *testing.T) {
	definition, points := candidateFixture()
	first, err := NewPatternCandidate("candidate-first", definition, points)
	if err != nil {
		t.Fatalf("NewPatternCandidate(first) error = %v", err)
	}
	laterPoints := cloneSwingPoints(points)
	for i := range laterPoints {
		laterPoints[i].PivotTime = laterPoints[i].PivotTime.Add(24 * time.Hour)
		laterPoints[i].ConfirmedAt = laterPoints[i].ConfirmedAt.Add(24 * time.Hour)
	}
	later, err := NewPatternCandidate("candidate-later", definition, laterPoints)
	if err != nil {
		t.Fatalf("NewPatternCandidate(later) error = %v", err)
	}
	stats, err := SummarizePatternCandidates([]PatternCandidate{later, first})
	if err != nil {
		t.Fatalf("SummarizePatternCandidates() error = %v", err)
	}
	if !stats[0].FirstDetectedAt.Equal(first.DetectedAt) || !stats[0].LastDetectedAt.Equal(later.DetectedAt) {
		t.Fatalf("unexpected detection range: %+v", stats[0])
	}
}

func TestSummarizePatternCandidatesRejectsDuplicateIDs(t *testing.T) {
	definition, points := candidateFixture()
	first, err := NewPatternCandidate("duplicate", definition, points)
	if err != nil {
		t.Fatalf("NewPatternCandidate(first) error = %v", err)
	}
	second := first
	second.DefinitionVersion++
	if _, err := SummarizePatternCandidates([]PatternCandidate{first, second}); err == nil {
		t.Fatal("SummarizePatternCandidates() error = nil, want duplicate ID error")
	}
}

func TestSummarizePatternCandidatesRejectsInvalidCandidate(t *testing.T) {
	definition, points := candidateFixture()
	candidate, err := NewPatternCandidate("candidate-invalid", definition, points)
	if err != nil {
		t.Fatalf("NewPatternCandidate() error = %v", err)
	}
	candidate.Status = CandidateConfirmed
	if _, err := SummarizePatternCandidates([]PatternCandidate{candidate}); err == nil {
		t.Fatal("SummarizePatternCandidates() error = nil, want candidate validation error")
	}
}

func TestSummarizePatternCandidatesEmpty(t *testing.T) {
	stats, err := SummarizePatternCandidates(nil)
	if err != nil {
		t.Fatalf("SummarizePatternCandidates() error = %v", err)
	}
	if len(stats) != 0 {
		t.Fatalf("statistics groups = %d, want 0", len(stats))
	}
}
