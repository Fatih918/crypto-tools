package experiment

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"
)

const WalkForwardTrialLineageSchemaVersion = 1

type WalkForwardTrialCandidate struct {
	CandidateID          string                 `json:"candidate_id"`
	ScheduleFingerprint  string                 `json:"schedule_fingerprint"`
	WindowID             string                 `json:"window_id"`
	SelectionFingerprint string                 `json:"selection_fingerprint,omitempty"`
	ExecutionFingerprint string                 `json:"execution_fingerprint,omitempty"`
	InputFingerprint     string                 `json:"input_fingerprint,omitempty"`
	Attempts             []ResearchTrialAttempt `json:"attempts"`
}

type WalkForwardTrialLineage struct {
	SchemaVersion         int                         `json:"schema_version"`
	ExperimentID          string                      `json:"experiment_id"`
	SourcePlanFingerprint string                      `json:"source_plan_fingerprint"`
	Candidates            []WalkForwardTrialCandidate `json:"candidates"`
	ExpectedCount         int                         `json:"expected_count"`
	ObservedCount         int                         `json:"observed_count"`
	SuccessfulCount       int                         `json:"successful_count"`
	FailedCount           int                         `json:"failed_count"`
	UnresolvedCount       int                         `json:"unresolved_count"`
	Complete              bool                        `json:"complete"`
	Fingerprint           string                      `json:"fingerprint"`
}

// BuildWalkForwardTrialLineage canonicalizes every scheduled window. A window
// without a persisted selection or execution remains present and unresolved.
func BuildWalkForwardTrialLineage(experimentID, sourcePlanFingerprint string, candidates []WalkForwardTrialCandidate) (WalkForwardTrialLineage, error) {
	if strings.TrimSpace(experimentID) != experimentID || experimentID == "" || !isLowerSHA256(sourcePlanFingerprint) {
		return WalkForwardTrialLineage{}, fmt.Errorf("%w: canonical experiment and source-plan fingerprint are required", ErrInvalidExperiment)
	}
	if len(candidates) > MaxResearchTrialLedgerEntries {
		return WalkForwardTrialLineage{}, fmt.Errorf("%w: walk-forward lineage exceeds candidate bound", ErrInvalidExperiment)
	}
	result := WalkForwardTrialLineage{
		SchemaVersion:         WalkForwardTrialLineageSchemaVersion,
		ExperimentID:          experimentID,
		SourcePlanFingerprint: sourcePlanFingerprint,
		Candidates:            append([]WalkForwardTrialCandidate(nil), candidates...),
		ExpectedCount:         len(candidates),
		ObservedCount:         len(candidates),
	}
	sort.Slice(result.Candidates, func(i, j int) bool { return result.Candidates[i].CandidateID < result.Candidates[j].CandidateID })
	seen := make(map[string]struct{}, len(result.Candidates))
	for i := range result.Candidates {
		candidate := &result.Candidates[i]
		if candidate.CandidateID == "" || strings.TrimSpace(candidate.CandidateID) != candidate.CandidateID ||
			!isLowerSHA256(candidate.ScheduleFingerprint) || !isLowerSHA256(candidate.WindowID) ||
			(candidate.SelectionFingerprint != "" && !isLowerSHA256(candidate.SelectionFingerprint)) ||
			(candidate.ExecutionFingerprint != "" && !isLowerSHA256(candidate.ExecutionFingerprint)) ||
			(candidate.InputFingerprint != "" && !isLowerSHA256(candidate.InputFingerprint)) ||
			len(candidate.Attempts) > MaxResearchTrialAttempts {
			return WalkForwardTrialLineage{}, fmt.Errorf("%w: invalid walk-forward candidate identity or bounds", ErrInvalidExperiment)
		}
		if _, exists := seen[candidate.CandidateID]; exists {
			return WalkForwardTrialLineage{}, fmt.Errorf("%w: duplicate walk-forward candidate %s", ErrInvalidExperiment, candidate.CandidateID)
		}
		seen[candidate.CandidateID] = struct{}{}
		sort.Slice(candidate.Attempts, func(i, j int) bool { return candidate.Attempts[i].Sequence < candidate.Attempts[j].Sequence })
		for j, attempt := range candidate.Attempts {
			if attempt.Sequence != j+1 || attempt.AttemptNumber <= 0 || !validResearchTrialOutcome(attempt.Outcome) ||
				attempt.OccurredAt.IsZero() || attempt.OccurredAt.Location() != time.UTC {
				return WalkForwardTrialLineage{}, fmt.Errorf("%w: invalid walk-forward attempt history", ErrInvalidExperiment)
			}
			if attempt.InputFingerprint != "" && !isLowerSHA256(attempt.InputFingerprint) ||
				attempt.ResultFingerprint != "" && !isLowerSHA256(attempt.ResultFingerprint) {
				return WalkForwardTrialLineage{}, fmt.Errorf("%w: invalid walk-forward attempt fingerprint", ErrInvalidExperiment)
			}
			if attempt.Outcome == ResearchTrialSucceeded && (attempt.BacktestRunID == "" || attempt.InputFingerprint == "" || attempt.ResultFingerprint == "") {
				return WalkForwardTrialLineage{}, fmt.Errorf("%w: successful walk-forward attempt requires run/input/result identities", ErrInvalidExperiment)
			}
			if (attempt.Outcome == ResearchTrialFailed || attempt.Outcome == ResearchTrialRetryScheduled) && attempt.ErrorCode == "" {
				return WalkForwardTrialLineage{}, fmt.Errorf("%w: failed or retrying walk-forward attempt requires an error code", ErrInvalidExperiment)
			}
			if j > 0 {
				previous := candidate.Attempts[j-1]
				if attempt.OccurredAt.Before(previous.OccurredAt) || attempt.AttemptNumber < previous.AttemptNumber ||
					attempt.AttemptNumber > previous.AttemptNumber+1 {
					return WalkForwardTrialLineage{}, fmt.Errorf("%w: non-monotonic walk-forward attempt history", ErrInvalidExperiment)
				}
				if attempt.AttemptNumber == previous.AttemptNumber+1 &&
					previous.Outcome != ResearchTrialFailed && previous.Outcome != ResearchTrialRetryScheduled {
					return WalkForwardTrialLineage{}, fmt.Errorf("%w: walk-forward retry followed a non-retryable state", ErrInvalidExperiment)
				}
			}
		}
		if len(candidate.Attempts) == 0 {
			result.UnresolvedCount++
			continue
		}
		switch candidate.Attempts[len(candidate.Attempts)-1].Outcome {
		case ResearchTrialSucceeded:
			result.SuccessfulCount++
		case ResearchTrialFailed:
			result.FailedCount++
		default:
			result.UnresolvedCount++
		}
	}
	result.Complete = result.UnresolvedCount == 0 && result.SuccessfulCount+result.FailedCount == result.ExpectedCount
	payload, err := json.Marshal(result)
	if err != nil {
		return WalkForwardTrialLineage{}, fmt.Errorf("encode walk-forward lineage: %w", err)
	}
	sum := sha256.Sum256(payload)
	result.Fingerprint = hex.EncodeToString(sum[:])
	return result, nil
}

func ValidateWalkForwardTrialLineage(lineage WalkForwardTrialLineage) error {
	if lineage.SchemaVersion != WalkForwardTrialLineageSchemaVersion || !isLowerSHA256(lineage.Fingerprint) {
		return fmt.Errorf("%w: invalid walk-forward lineage schema or fingerprint", ErrInvalidExperiment)
	}
	rebuilt, err := BuildWalkForwardTrialLineage(lineage.ExperimentID, lineage.SourcePlanFingerprint, lineage.Candidates)
	if err != nil {
		return err
	}
	if rebuilt.Fingerprint != lineage.Fingerprint || rebuilt.ExpectedCount != lineage.ExpectedCount ||
		rebuilt.ObservedCount != lineage.ObservedCount ||
		rebuilt.SuccessfulCount != lineage.SuccessfulCount || rebuilt.FailedCount != lineage.FailedCount ||
		rebuilt.UnresolvedCount != lineage.UnresolvedCount || rebuilt.Complete != lineage.Complete {
		return fmt.Errorf("%w: walk-forward lineage differs from canonical reconstruction", ErrInvalidExperiment)
	}
	return nil
}
