package experiment

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

const SensitivityTrialLineageSchemaVersion = 1

type SensitivityTrialOutcome string

const (
	SensitivityTrialSuccessful SensitivityTrialOutcome = "successful"
	SensitivityTrialFailed     SensitivityTrialOutcome = "failed"
	SensitivityTrialUnresolved SensitivityTrialOutcome = "unresolved"
)

type SensitivityTrialCandidateEvidence struct {
	CandidateID          string                  `json:"candidate_id"`
	Outcome              SensitivityTrialOutcome `json:"outcome"`
	LifecycleFingerprint string                  `json:"lifecycle_fingerprint,omitempty"`
	ResultFingerprint    string                  `json:"result_fingerprint,omitempty"`
}

type SensitivityTrialLineage struct {
	SchemaVersion          int    `json:"schema_version"`
	SensitivityFingerprint string `json:"sensitivity_fingerprint"`
	TrialsConsidered       int    `json:"trials_considered"`
	SuccessfulTrials       int    `json:"successful_trials"`
	FailedTrials           int    `json:"failed_trials"`
	UnresolvedTrials       int    `json:"unresolved_trials"`
	Complete               bool   `json:"complete"`
	Fingerprint            string `json:"fingerprint"`
}

// BuildSensitivityTrialLineage accounts for every immutable sensitivity
// candidate. Non-terminal or never-started candidates remain unresolved;
// they are never silently reclassified as failed.
func BuildSensitivityTrialLineage(
	sensitivityFingerprint string,
	candidates []SensitivityTrialCandidateEvidence,
) (SensitivityTrialLineage, error) {
	if !isValidationSHA256(sensitivityFingerprint) {
		return SensitivityTrialLineage{}, fmt.Errorf("%w: sensitivity fingerprint must be lowercase SHA-256", ErrInvalidExperiment)
	}
	if len(candidates) == 0 || len(candidates) > 16 {
		return SensitivityTrialLineage{}, fmt.Errorf("%w: sensitivity candidate inventory must contain 1 to 16 candidates", ErrInvalidExperiment)
	}

	ordered := append([]SensitivityTrialCandidateEvidence(nil), candidates...)
	sort.Slice(ordered, func(i, j int) bool { return ordered[i].CandidateID < ordered[j].CandidateID })

	seen := make(map[string]struct{}, len(ordered))
	successful, failed, unresolved := 0, 0, 0
	for _, candidate := range ordered {
		if strings.TrimSpace(candidate.CandidateID) != candidate.CandidateID || candidate.CandidateID == "" {
			return SensitivityTrialLineage{}, fmt.Errorf("%w: sensitivity candidate ID is required and must be canonical", ErrInvalidExperiment)
		}
		if _, exists := seen[candidate.CandidateID]; exists {
			return SensitivityTrialLineage{}, fmt.Errorf("%w: duplicate sensitivity candidate %q", ErrInvalidExperiment, candidate.CandidateID)
		}
		seen[candidate.CandidateID] = struct{}{}
		if candidate.LifecycleFingerprint != "" && !isValidationSHA256(candidate.LifecycleFingerprint) {
			return SensitivityTrialLineage{}, fmt.Errorf("%w: candidate %q has an invalid lifecycle fingerprint", ErrInvalidExperiment, candidate.CandidateID)
		}
		if candidate.ResultFingerprint != "" && !isValidationSHA256(candidate.ResultFingerprint) {
			return SensitivityTrialLineage{}, fmt.Errorf("%w: candidate %q has an invalid result fingerprint", ErrInvalidExperiment, candidate.CandidateID)
		}
		switch candidate.Outcome {
		case SensitivityTrialSuccessful:
			if !isValidationSHA256(candidate.LifecycleFingerprint) || !isValidationSHA256(candidate.ResultFingerprint) {
				return SensitivityTrialLineage{}, fmt.Errorf("%w: successful candidate %q requires verified lifecycle and result fingerprints", ErrInvalidExperiment, candidate.CandidateID)
			}
			successful++
		case SensitivityTrialFailed:
			if !isValidationSHA256(candidate.LifecycleFingerprint) || candidate.ResultFingerprint != "" {
				return SensitivityTrialLineage{}, fmt.Errorf("%w: failed candidate %q requires terminal lifecycle evidence and no result fingerprint", ErrInvalidExperiment, candidate.CandidateID)
			}
			failed++
		case SensitivityTrialUnresolved:
			if candidate.ResultFingerprint != "" {
				return SensitivityTrialLineage{}, fmt.Errorf("%w: unresolved candidate %q cannot expose a result fingerprint", ErrInvalidExperiment, candidate.CandidateID)
			}
			unresolved++
		default:
			return SensitivityTrialLineage{}, fmt.Errorf("%w: candidate %q has unsupported outcome %q", ErrInvalidExperiment, candidate.CandidateID, candidate.Outcome)
		}
	}

	payload := struct {
		SchemaVersion          int                                 `json:"schema_version"`
		SensitivityFingerprint string                              `json:"sensitivity_fingerprint"`
		Candidates             []SensitivityTrialCandidateEvidence `json:"candidates"`
	}{
		SchemaVersion:          SensitivityTrialLineageSchemaVersion,
		SensitivityFingerprint: sensitivityFingerprint,
		Candidates:             ordered,
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return SensitivityTrialLineage{}, fmt.Errorf("%w: encode sensitivity trial lineage: %v", ErrInvalidExperiment, err)
	}
	sum := sha256.Sum256(encoded)
	return SensitivityTrialLineage{
		SchemaVersion:          SensitivityTrialLineageSchemaVersion,
		SensitivityFingerprint: sensitivityFingerprint,
		TrialsConsidered:       len(ordered),
		SuccessfulTrials:       successful,
		FailedTrials:           failed,
		UnresolvedTrials:       unresolved,
		Complete:               unresolved == 0,
		Fingerprint:            hex.EncodeToString(sum[:]),
	}, nil
}
