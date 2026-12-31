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

const (
	ResearchTrialLedgerSchemaVersion = 1
	MaxResearchTrialLedgerEntries    = 10000
	MaxResearchTrialAttempts         = 1000
)

type ResearchTrialFamily string

const (
	ResearchTrialBase        ResearchTrialFamily = "base_trial"
	ResearchTrialSensitivity ResearchTrialFamily = "sensitivity_candidate"
	ResearchTrialInteraction ResearchTrialFamily = "interaction_candidate"
	ResearchTrialWalkForward ResearchTrialFamily = "walk_forward_window"
)

var requiredResearchTrialFamilies = []ResearchTrialFamily{
	ResearchTrialBase, ResearchTrialSensitivity, ResearchTrialInteraction, ResearchTrialWalkForward,
}

type ResearchTrialOutcome string

const (
	ResearchTrialAccepted       ResearchTrialOutcome = "accepted"
	ResearchTrialStarted        ResearchTrialOutcome = "started"
	ResearchTrialRetryScheduled ResearchTrialOutcome = "retry_scheduled"
	ResearchTrialSucceeded      ResearchTrialOutcome = "succeeded"
	ResearchTrialFailed         ResearchTrialOutcome = "failed"
	ResearchTrialRejected       ResearchTrialOutcome = "rejected"
	ResearchTrialCancelled      ResearchTrialOutcome = "cancelled"
)

type ResearchTrialAttempt struct {
	Sequence          int                  `json:"sequence"`
	AttemptNumber     int                  `json:"attempt_number"`
	Outcome           ResearchTrialOutcome `json:"outcome"`
	BacktestRunID     string               `json:"backtest_run_id,omitempty"`
	InputFingerprint  string               `json:"input_fingerprint,omitempty"`
	ResultFingerprint string               `json:"result_fingerprint,omitempty"`
	OccurredAt        time.Time            `json:"occurred_at"`
	ErrorCode         string               `json:"error_code,omitempty"`
}

type ResearchTrialCandidate struct {
	Family               ResearchTrialFamily    `json:"family"`
	CandidateID          string                 `json:"candidate_id"`
	SourceFingerprint    string                 `json:"source_fingerprint"`
	ParameterFingerprint string                 `json:"parameter_fingerprint"`
	InputFingerprint     string                 `json:"input_fingerprint"`
	Attempts             []ResearchTrialAttempt `json:"attempts"`
}

type ResearchTrialSourceCoverage struct {
	Family                       ResearchTrialFamily `json:"family"`
	SourceVerified               bool                `json:"source_verified"`
	ExpectedCandidateCount       int                 `json:"expected_candidate_count"`
	ObservedCandidateCount       int                 `json:"observed_candidate_count"`
	ExcludedCandidateCount       int                 `json:"excluded_candidate_count"`
	ExclusionEvidenceFingerprint string              `json:"exclusion_evidence_fingerprint,omitempty"`
	Reason                       string              `json:"reason,omitempty"`
}

type ResearchTrialLedger struct {
	SchemaVersion         int                           `json:"schema_version"`
	ExperimentID          string                        `json:"experiment_id"`
	SourcePlanFingerprint string                        `json:"source_plan_fingerprint"`
	Candidates            []ResearchTrialCandidate      `json:"candidates"`
	Coverage              []ResearchTrialSourceCoverage `json:"coverage"`
	TrialsConsidered      int                           `json:"trials_considered"`
	SuccessfulTrials      int                           `json:"successful_trials"`
	FailedTrials          int                           `json:"failed_trials"`
	UnresolvedTrials      int                           `json:"unresolved_trials"`
	Complete              bool                          `json:"complete"`
	Fingerprint           string                        `json:"fingerprint"`
}

// BuildResearchTrialLedger canonicalizes trial candidates and every recorded
// attempt across all declared research families. The caller must supply data
// already read and verified by family-specific immutable repositories.
func BuildResearchTrialLedger(experimentID, sourcePlanFingerprint string, candidates []ResearchTrialCandidate, coverage []ResearchTrialSourceCoverage) (ResearchTrialLedger, error) {
	if strings.TrimSpace(experimentID) != experimentID || experimentID == "" || !isLowerSHA256(sourcePlanFingerprint) {
		return ResearchTrialLedger{}, fmt.Errorf("%w: canonical experiment ID and source-plan SHA-256 are required", ErrInvalidExperiment)
	}
	if len(candidates) > MaxResearchTrialLedgerEntries {
		return ResearchTrialLedger{}, fmt.Errorf("%w: research trial ledger exceeds %d candidates", ErrInvalidExperiment, MaxResearchTrialLedgerEntries)
	}
	if len(coverage) != len(requiredResearchTrialFamilies) {
		return ResearchTrialLedger{}, fmt.Errorf("%w: explicit source coverage is required for every research trial family", ErrInvalidExperiment)
	}
	result := ResearchTrialLedger{
		SchemaVersion:         ResearchTrialLedgerSchemaVersion,
		ExperimentID:          experimentID,
		SourcePlanFingerprint: sourcePlanFingerprint,
		Candidates:            append([]ResearchTrialCandidate(nil), candidates...),
		Coverage:              append([]ResearchTrialSourceCoverage(nil), coverage...),
	}
	sort.Slice(result.Candidates, func(i, j int) bool {
		if result.Candidates[i].Family == result.Candidates[j].Family {
			return result.Candidates[i].CandidateID < result.Candidates[j].CandidateID
		}
		return result.Candidates[i].Family < result.Candidates[j].Family
	})
	sort.Slice(result.Coverage, func(i, j int) bool { return result.Coverage[i].Family < result.Coverage[j].Family })

	coverageByFamily := make(map[ResearchTrialFamily]ResearchTrialSourceCoverage, len(coverage))
	for _, item := range result.Coverage {
		if !validResearchTrialFamily(item.Family) || item.ExpectedCandidateCount < 0 ||
			item.ObservedCandidateCount < 0 || item.ExcludedCandidateCount < 0 ||
			item.ObservedCandidateCount != item.ExpectedCandidateCount {
			return ResearchTrialLedger{}, fmt.Errorf("%w: invalid or incomplete source coverage for %q", ErrInvalidExperiment, item.Family)
		}
		if _, exists := coverageByFamily[item.Family]; exists {
			return ResearchTrialLedger{}, fmt.Errorf("%w: duplicate source coverage for %q", ErrInvalidExperiment, item.Family)
		}
		if item.ExcludedCandidateCount > 0 && !isLowerSHA256(item.ExclusionEvidenceFingerprint) {
			return ResearchTrialLedger{}, fmt.Errorf("%w: excluded candidates require a verified exclusion evidence fingerprint", ErrInvalidExperiment)
		}
		if item.ExcludedCandidateCount == 0 && item.ExclusionEvidenceFingerprint != "" {
			return ResearchTrialLedger{}, fmt.Errorf("%w: exclusion fingerprint supplied without excluded candidates", ErrInvalidExperiment)
		}
		coverageByFamily[item.Family] = item
	}
	for _, family := range requiredResearchTrialFamilies {
		if _, ok := coverageByFamily[family]; !ok {
			return ResearchTrialLedger{}, fmt.Errorf("%w: missing coverage declaration for %q", ErrInvalidExperiment, family)
		}
	}

	seen := make(map[string]struct{}, len(result.Candidates))
	counts := make(map[ResearchTrialFamily]int, len(requiredResearchTrialFamilies))
	for i := range result.Candidates {
		candidate := &result.Candidates[i]
		if !validResearchTrialFamily(candidate.Family) || strings.TrimSpace(candidate.CandidateID) != candidate.CandidateID ||
			candidate.CandidateID == "" || !isLowerSHA256(candidate.SourceFingerprint) ||
			!isLowerSHA256(candidate.ParameterFingerprint) || !isLowerSHA256(candidate.InputFingerprint) ||
			len(candidate.Attempts) > MaxResearchTrialAttempts {
			return ResearchTrialLedger{}, fmt.Errorf("%w: candidate %d has invalid identity or bounds", ErrInvalidExperiment, i)
		}
		key := string(candidate.Family) + ":" + candidate.CandidateID
		if _, exists := seen[key]; exists {
			return ResearchTrialLedger{}, fmt.Errorf("%w: duplicate research candidate %s", ErrInvalidExperiment, key)
		}
		seen[key] = struct{}{}
		counts[candidate.Family]++
		sort.Slice(candidate.Attempts, func(i, j int) bool { return candidate.Attempts[i].Sequence < candidate.Attempts[j].Sequence })
		for j, attempt := range candidate.Attempts {
			if attempt.Sequence != j+1 || attempt.AttemptNumber <= 0 || !validResearchTrialOutcome(attempt.Outcome) ||
				attempt.OccurredAt.IsZero() || attempt.OccurredAt.Location() != time.UTC {
				return ResearchTrialLedger{}, fmt.Errorf("%w: candidate %s attempt history is invalid or non-contiguous", ErrInvalidExperiment, key)
			}
			if attempt.BacktestRunID != "" && (strings.TrimSpace(attempt.BacktestRunID) != attempt.BacktestRunID) {
				return ResearchTrialLedger{}, fmt.Errorf("%w: candidate %s has non-canonical run ID", ErrInvalidExperiment, key)
			}
			if attempt.InputFingerprint != "" && !isLowerSHA256(attempt.InputFingerprint) {
				return ResearchTrialLedger{}, fmt.Errorf("%w: candidate %s has invalid attempt input fingerprint", ErrInvalidExperiment, key)
			}
			if attempt.ResultFingerprint != "" && !isLowerSHA256(attempt.ResultFingerprint) {
				return ResearchTrialLedger{}, fmt.Errorf("%w: candidate %s has invalid attempt result fingerprint", ErrInvalidExperiment, key)
			}
			if attempt.Outcome == ResearchTrialSucceeded && (attempt.BacktestRunID == "" || attempt.InputFingerprint == "" || attempt.ResultFingerprint == "") {
				return ResearchTrialLedger{}, fmt.Errorf("%w: successful attempt requires run, input, and result identities", ErrInvalidExperiment)
			}
			if (attempt.Outcome == ResearchTrialFailed || attempt.Outcome == ResearchTrialRejected || attempt.Outcome == ResearchTrialRetryScheduled) && strings.TrimSpace(attempt.ErrorCode) == "" {
				return ResearchTrialLedger{}, fmt.Errorf("%w: failed/rejected/retry attempt requires an error code", ErrInvalidExperiment)
			}
			if j > 0 {
				previous := candidate.Attempts[j-1]
				if attempt.OccurredAt.Before(previous.OccurredAt) || attempt.AttemptNumber < previous.AttemptNumber || attempt.AttemptNumber > previous.AttemptNumber+1 {
					return ResearchTrialLedger{}, fmt.Errorf("%w: candidate %s attempt history is not monotonic", ErrInvalidExperiment, key)
				}
				if attempt.AttemptNumber == previous.AttemptNumber+1 && previous.Outcome != ResearchTrialFailed && previous.Outcome != ResearchTrialRejected && previous.Outcome != ResearchTrialRetryScheduled {
					return ResearchTrialLedger{}, fmt.Errorf("%w: candidate %s advanced attempt before previous attempt failed", ErrInvalidExperiment, key)
				}
			}
		}
		result.TrialsConsidered++
		if len(candidate.Attempts) == 0 {
			result.UnresolvedTrials++
			continue
		}
		switch candidate.Attempts[len(candidate.Attempts)-1].Outcome {
		case ResearchTrialSucceeded:
			result.SuccessfulTrials++
		case ResearchTrialFailed, ResearchTrialRejected:
			result.FailedTrials++
		default:
			result.UnresolvedTrials++
		}
	}
	result.Complete = true
	for family, item := range coverageByFamily {
		if item.ObservedCandidateCount != counts[family] || !item.SourceVerified {
			result.Complete = false
		}
		if item.ExcludedCandidateCount > 0 {
			result.Complete = false
		}
	}
	result.Complete = result.Complete && result.UnresolvedTrials == 0 &&
		result.SuccessfulTrials+result.FailedTrials == result.TrialsConsidered
	fingerprint, err := fingerprintResearchTrialLedger(result)
	if err != nil {
		return ResearchTrialLedger{}, err
	}
	result.Fingerprint = fingerprint
	return result, nil
}

func ValidateResearchTrialLedger(ledger ResearchTrialLedger) error {
	if ledger.SchemaVersion != ResearchTrialLedgerSchemaVersion || !isLowerSHA256(ledger.Fingerprint) {
		return fmt.Errorf("%w: research trial ledger schema or fingerprint is invalid", ErrInvalidExperiment)
	}
	rebuilt, err := BuildResearchTrialLedger(ledger.ExperimentID, ledger.SourcePlanFingerprint, ledger.Candidates, ledger.Coverage)
	if err != nil {
		return err
	}
	if rebuilt.Fingerprint != ledger.Fingerprint || rebuilt.TrialsConsidered != ledger.TrialsConsidered ||
		rebuilt.SuccessfulTrials != ledger.SuccessfulTrials || rebuilt.FailedTrials != ledger.FailedTrials ||
		rebuilt.UnresolvedTrials != ledger.UnresolvedTrials || rebuilt.Complete != ledger.Complete {
		return fmt.Errorf("%w: research trial ledger differs from its canonical reconstruction", ErrInvalidExperiment)
	}
	return nil
}

func validResearchTrialFamily(value ResearchTrialFamily) bool {
	for _, family := range requiredResearchTrialFamilies {
		if value == family {
			return true
		}
	}
	return false
}

func validResearchTrialOutcome(value ResearchTrialOutcome) bool {
	switch value {
	case ResearchTrialAccepted, ResearchTrialStarted, ResearchTrialRetryScheduled,
		ResearchTrialSucceeded, ResearchTrialFailed, ResearchTrialRejected, ResearchTrialCancelled:
		return true
	default:
		return false
	}
}

func fingerprintResearchTrialLedger(ledger ResearchTrialLedger) (string, error) {
	ledger.Fingerprint = ""
	payload, err := json.Marshal(ledger)
	if err != nil {
		return "", fmt.Errorf("encode research trial ledger: %w", err)
	}
	sum := sha256.Sum256(payload)
	return hex.EncodeToString(sum[:]), nil
}
