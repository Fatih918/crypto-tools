package patterns

import (
	"errors"
	"fmt"
	"strings"
)

// NewPatternCandidates converts validated search results into in-memory
// candidates. Candidate IDs are supplied by the caller and correspond
// positionally to matches; this keeps identity policy outside the domain
// package while preserving deterministic result ordering.
func NewPatternCandidates(definition PatternDefinition, matches []PatternMatch, candidateIDs []string) ([]PatternCandidate, error) {
	if err := definition.Validate(); err != nil {
		return nil, fmt.Errorf("validate pattern definition: %w", err)
	}
	if len(matches) != len(candidateIDs) {
		return nil, errors.New("candidate ID count must equal pattern match count")
	}
	if len(matches) == 0 {
		return []PatternCandidate{}, nil
	}

	candidates := make([]PatternCandidate, 0, len(matches))
	seenIDs := make(map[string]struct{}, len(candidateIDs))
	previousStart := -1
	for i, match := range matches {
		if err := match.Validate(); err != nil {
			return nil, fmt.Errorf("validate pattern match %d: %w", i, err)
		}
		if match.DefinitionID != definition.ID || match.DefinitionVersion != definition.Version {
			return nil, fmt.Errorf("pattern match %d: definition identity/version does not match supplied definition", i)
		}
		if match.StartPointIndex <= previousStart {
			return nil, fmt.Errorf("pattern match %d: matches must be ordered by ascending start offset", i)
		}
		previousStart = match.StartPointIndex

		id := strings.TrimSpace(candidateIDs[i])
		if id == "" {
			return nil, fmt.Errorf("candidate ID %d is required", i)
		}
		if _, exists := seenIDs[id]; exists {
			return nil, fmt.Errorf("candidate ID %d is duplicated", i)
		}
		seenIDs[id] = struct{}{}

		matched, err := MatchPatternDefinition(definition, match.Points)
		if err != nil {
			return nil, fmt.Errorf("revalidate pattern match %d: %w", i, err)
		}
		if !matched {
			return nil, fmt.Errorf("pattern match %d no longer satisfies definition", i)
		}

		candidate, err := NewPatternCandidate(id, definition, match.Points)
		if err != nil {
			return nil, fmt.Errorf("create candidate from pattern match %d: %w", i, err)
		}
		candidates = append(candidates, candidate)
	}
	return candidates, nil
}
