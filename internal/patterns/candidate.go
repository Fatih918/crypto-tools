package patterns

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

// CandidateStatus describes the lifecycle state of a geometric pattern match.
type CandidateStatus string

const (
	CandidatePending     CandidateStatus = "candidate"
	CandidateConfirmed   CandidateStatus = "confirmed"
	CandidateInvalidated CandidateStatus = "invalidated"
)

// PatternCandidate is an immutable-by-convention snapshot of one matched
// definition window and its lifecycle state. Persistence and transition
// history are intentionally outside this domain contract.
type PatternCandidate struct {
	ID                string          `json:"id"`
	DefinitionID      string          `json:"definition_id"`
	DefinitionVersion int             `json:"definition_version"`
	Points            []SwingPoint    `json:"points"`
	DetectedAt        time.Time       `json:"detected_at"`
	Status            CandidateStatus `json:"status"`
	ResolvedAt        *time.Time      `json:"resolved_at,omitempty"`
	ResolutionReason  string          `json:"resolution_reason,omitempty"`
}

// NewPatternCandidate creates a candidate only when points match the supplied
// definition. DetectedAt is the final point's confirmation time, ensuring the
// candidate cannot appear before its complete swing window is observable.
func NewPatternCandidate(id string, definition PatternDefinition, points []SwingPoint) (PatternCandidate, error) {
	if strings.TrimSpace(id) == "" {
		return PatternCandidate{}, errors.New("candidate ID is required")
	}
	matched, err := MatchPatternDefinition(definition, points)
	if err != nil {
		return PatternCandidate{}, fmt.Errorf("match candidate window: %w", err)
	}
	if !matched {
		return PatternCandidate{}, errors.New("candidate window does not match pattern definition")
	}

	candidate := PatternCandidate{
		ID:                id,
		DefinitionID:      definition.ID,
		DefinitionVersion: definition.Version,
		Points:            cloneSwingPoints(points),
		DetectedAt:        points[len(points)-1].ConfirmedAt,
		Status:            CandidatePending,
	}
	return candidate, nil
}

// Validate checks candidate identity, matched-window metadata, and lifecycle
// invariants. It does not re-evaluate a definition whose contents may have
// changed; the definition ID and version identify that external contract.
func (candidate PatternCandidate) Validate() error {
	if strings.TrimSpace(candidate.ID) == "" {
		return errors.New("candidate ID is required")
	}
	if strings.TrimSpace(candidate.DefinitionID) == "" {
		return errors.New("candidate definition ID is required")
	}
	if candidate.DefinitionVersion <= 0 {
		return errors.New("candidate definition version must be positive")
	}
	if len(candidate.Points) < 2 {
		return errors.New("candidate requires at least two matched swing points")
	}
	if err := validateSwingPointSequence(candidate.Points); err != nil {
		return fmt.Errorf("validate candidate points: %w", err)
	}
	if err := validateUTC(candidate.DetectedAt); err != nil {
		return fmt.Errorf("candidate detected time: %w", err)
	}
	if !candidate.DetectedAt.Equal(candidate.Points[len(candidate.Points)-1].ConfirmedAt) {
		return errors.New("candidate detected time must equal the final swing confirmation time")
	}

	switch candidate.Status {
	case CandidatePending:
		if candidate.ResolvedAt != nil || strings.TrimSpace(candidate.ResolutionReason) != "" {
			return errors.New("pending candidate must not have resolution metadata")
		}
	case CandidateConfirmed, CandidateInvalidated:
		if candidate.ResolvedAt == nil {
			return errors.New("resolved candidate requires a resolution time")
		}
		if err := validateUTC(*candidate.ResolvedAt); err != nil {
			return fmt.Errorf("candidate resolution time: %w", err)
		}
		if candidate.ResolvedAt.Before(candidate.DetectedAt) {
			return errors.New("candidate resolution time must not precede detection")
		}
		if strings.TrimSpace(candidate.ResolutionReason) == "" {
			return errors.New("resolved candidate requires a resolution reason")
		}
	default:
		return fmt.Errorf("unknown candidate status %q", candidate.Status)
	}
	return nil
}

// TransitionPatternCandidate resolves a pending candidate. Confirmation and
// invalidation are explicit caller-supplied decisions; this function does not
// infer price-action rules or permit transitions between terminal states.
func TransitionPatternCandidate(candidate PatternCandidate, target CandidateStatus, at time.Time, reason string) (PatternCandidate, error) {
	if err := candidate.Validate(); err != nil {
		return PatternCandidate{}, fmt.Errorf("validate candidate: %w", err)
	}
	if candidate.Status != CandidatePending {
		return PatternCandidate{}, errors.New("only pending candidates can transition")
	}
	if target != CandidateConfirmed && target != CandidateInvalidated {
		return PatternCandidate{}, fmt.Errorf("unsupported candidate transition target %q", target)
	}
	if err := validateUTC(at); err != nil {
		return PatternCandidate{}, fmt.Errorf("transition time: %w", err)
	}
	if at.Before(candidate.DetectedAt) {
		return PatternCandidate{}, errors.New("transition time must not precede candidate detection")
	}
	if strings.TrimSpace(reason) == "" {
		return PatternCandidate{}, errors.New("transition reason is required")
	}

	resolvedAt := at
	updated := candidate
	updated.Points = cloneSwingPoints(candidate.Points)
	updated.Status = target
	updated.ResolvedAt = &resolvedAt
	updated.ResolutionReason = strings.TrimSpace(reason)
	return updated, nil
}

func validateUTC(value time.Time) error {
	if value.IsZero() {
		return errors.New("timestamp is required")
	}
	if _, offset := value.Zone(); offset != 0 {
		return errors.New("timestamp must be UTC")
	}
	return nil
}

func cloneSwingPoints(points []SwingPoint) []SwingPoint {
	return append([]SwingPoint(nil), points...)
}
