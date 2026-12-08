package patterns

import (
	"errors"
	"fmt"
	"sort"
	"time"
)

// PatternDetectionStatistics contains lifecycle counts for one pattern
// definition version. Counts describe observed candidate states only; they
// are not predictive-performance or trading-success metrics.
type PatternDetectionStatistics struct {
	DefinitionID      string    `json:"definition_id"`
	DefinitionVersion int       `json:"definition_version"`
	Total             int       `json:"total"`
	Pending           int       `json:"pending"`
	Confirmed         int       `json:"confirmed"`
	Invalidated       int       `json:"invalidated"`
	FirstDetectedAt   time.Time `json:"first_detected_at"`
	LastDetectedAt    time.Time `json:"last_detected_at"`
}

// SummarizePatternCandidates validates and aggregates candidates by definition
// identity and version. Results are sorted by definition ID, then version.
func SummarizePatternCandidates(candidates []PatternCandidate) ([]PatternDetectionStatistics, error) {
	type definitionKey struct {
		id      string
		version int
	}

	statistics := make(map[definitionKey]*PatternDetectionStatistics)
	seenIDs := make(map[string]struct{}, len(candidates))
	for i, candidate := range candidates {
		if err := candidate.Validate(); err != nil {
			return nil, fmt.Errorf("validate candidate %d: %w", i, err)
		}
		if _, exists := seenIDs[candidate.ID]; exists {
			return nil, fmt.Errorf("candidate %d: duplicate candidate ID %q", i, candidate.ID)
		}
		seenIDs[candidate.ID] = struct{}{}

		key := definitionKey{id: candidate.DefinitionID, version: candidate.DefinitionVersion}
		summary := statistics[key]
		if summary == nil {
			summary = &PatternDetectionStatistics{
				DefinitionID:      candidate.DefinitionID,
				DefinitionVersion: candidate.DefinitionVersion,
				FirstDetectedAt:   candidate.DetectedAt,
				LastDetectedAt:    candidate.DetectedAt,
			}
			statistics[key] = summary
		}
		summary.Total++
		if candidate.DetectedAt.Before(summary.FirstDetectedAt) {
			summary.FirstDetectedAt = candidate.DetectedAt
		}
		if candidate.DetectedAt.After(summary.LastDetectedAt) {
			summary.LastDetectedAt = candidate.DetectedAt
		}

		switch candidate.Status {
		case CandidatePending:
			summary.Pending++
		case CandidateConfirmed:
			summary.Confirmed++
		case CandidateInvalidated:
			summary.Invalidated++
		default:
			return nil, errors.New("candidate has unsupported lifecycle status")
		}
	}

	result := make([]PatternDetectionStatistics, 0, len(statistics))
	for _, summary := range statistics {
		result = append(result, *summary)
	}
	sort.Slice(result, func(i, j int) bool {
		if result[i].DefinitionID != result[j].DefinitionID {
			return result[i].DefinitionID < result[j].DefinitionID
		}
		return result[i].DefinitionVersion < result[j].DefinitionVersion
	})
	return result, nil
}
