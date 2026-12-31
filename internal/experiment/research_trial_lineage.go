package experiment

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

const ResearchTrialLedgerSchemaVersion = 1

// BuildMultipleTestingEvidence derives the base candidate family from the
// integrity-verified M14 selection artifact. Families without durable,
// authoritative sources remain explicitly missing.
func BuildMultipleTestingEvidence(
	experimentID string,
	protocol ValidationProtocol,
	artifact *SelectionArtifact,
	missingSourceFamilies []string,
	sourceFamilyFingerprints map[string]string,
) (MultipleTestingEvidence, error) {
	if strings.TrimSpace(experimentID) != experimentID || experimentID == "" {
		return MultipleTestingEvidence{}, fmt.Errorf("%w: experiment ID is required", ErrInvalidExperiment)
	}
	if err := protocol.Validate(); err != nil {
		return MultipleTestingEvidence{}, fmt.Errorf("%w: validation protocol: %v", ErrInvalidExperiment, err)
	}

	missing := append([]string(nil), missingSourceFamilies...)
	if artifact == nil {
		missing = append(missing, "base_experiment_trials")
	}
	sort.Strings(missing)
	for i, family := range missing {
		if family == "" || strings.TrimSpace(family) != family ||
			(family != "base_experiment_trials" && family != "parameter_sensitivity" &&
				family != "parameter_interactions" && family != "walk_forward") {
			return MultipleTestingEvidence{}, fmt.Errorf("%w: unknown or invalid missing trial source family %q", ErrInvalidExperiment, family)
		}
		if i > 0 && missing[i-1] == family {
			return MultipleTestingEvidence{}, fmt.Errorf("%w: duplicate missing trial source family %q", ErrInvalidExperiment, family)
		}
	}

	candidateCount, successful, failed := 0, 0, 0
	metric, selectionFingerprint := "", ""
	if artifact != nil {
		if !isValidationSHA256(artifact.Fingerprint) ||
			artifact.DatasetFingerprint != protocol.BaseInput.Dataset.Fingerprint ||
			artifact.PlanFingerprint == "" || len(artifact.Candidates) == 0 {
			return MultipleTestingEvidence{}, fmt.Errorf("%w: selection artifact does not match protocol dataset", ErrInvalidExperiment)
		}
		if containsString(missing, "base_experiment_trials") {
			return MultipleTestingEvidence{}, fmt.Errorf("%w: base trial family cannot be both present and missing", ErrInvalidExperiment)
		}
		candidateCount = len(artifact.Candidates)
		selectionFingerprint = artifact.Fingerprint
		metric = string(artifact.Policy.PrimaryMetric)
		if strings.TrimSpace(metric) == "" {
			return MultipleTestingEvidence{}, fmt.Errorf("%w: selection metric is required", ErrInvalidExperiment)
		}
		for _, candidate := range artifact.Candidates {
			switch candidate.Status {
			case TrialSucceeded:
				successful++
			case TrialFailed, TrialCancelled:
				failed++
			default:
				return MultipleTestingEvidence{}, fmt.Errorf("%w: candidate %q has non-terminal status %q", ErrInvalidExperiment, candidate.TrialID, candidate.Status)
			}
		}
		if successful+failed != candidateCount {
			return MultipleTestingEvidence{}, fmt.Errorf("%w: candidate outcome accounting is incomplete", ErrInvalidExperiment)
		}
		if sourceFamilyFingerprints["base_experiment_trials"] != artifact.Fingerprint {
			return MultipleTestingEvidence{}, fmt.Errorf("%w: source-family fingerprints must include the verified base trial artifact", ErrInvalidExperiment)
		}
	} else if _, exists := sourceFamilyFingerprints["base_experiment_trials"]; exists {
		return MultipleTestingEvidence{}, fmt.Errorf("%w: base trial fingerprint supplied without a verified selection artifact", ErrInvalidExperiment)
	}

	if len(sourceFamilyFingerprints) == 0 {
		return MultipleTestingEvidence{}, fmt.Errorf("%w: at least one source-family inventory fingerprint is required", ErrInvalidExperiment)
	}
	familyFingerprints := make(map[string]string, len(sourceFamilyFingerprints))
	sourceFamilies := make([]string, 0, len(sourceFamilyFingerprints))
	for family, fingerprint := range sourceFamilyFingerprints {
		if strings.TrimSpace(family) != family || family == "" || !isValidationSHA256(fingerprint) {
			return MultipleTestingEvidence{}, fmt.Errorf("%w: invalid source-family fingerprint for %q", ErrInvalidExperiment, family)
		}
		familyFingerprints[family] = fingerprint
		sourceFamilies = append(sourceFamilies, family)
	}
	sort.Strings(sourceFamilies)

	payload := struct {
		SchemaVersion                int               `json:"schema_version"`
		ExperimentID                 string            `json:"experiment_id"`
		ProtocolFingerprint          string            `json:"protocol_fingerprint"`
		SelectionArtifactFingerprint string            `json:"selection_artifact_fingerprint,omitempty"`
		SelectionMetric              string            `json:"selection_metric"`
		CandidateCount               int               `json:"candidate_count"`
		SuccessfulTrials             int               `json:"successful_trials"`
		FailedTrials                 int               `json:"failed_trials"`
		SourceFamilyFingerprints     map[string]string `json:"source_family_fingerprints"`
		MissingSourceFamilies        []string          `json:"missing_source_families"`
	}{
		SchemaVersion:                ResearchTrialLedgerSchemaVersion,
		ExperimentID:                 experimentID,
		ProtocolFingerprint:          protocol.Fingerprint,
		SelectionArtifactFingerprint: selectionFingerprint,
		SelectionMetric:              metric,
		CandidateCount:               candidateCount,
		SuccessfulTrials:             successful,
		FailedTrials:                 failed,
		SourceFamilyFingerprints:     familyFingerprints,
		MissingSourceFamilies:        missing,
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return MultipleTestingEvidence{}, fmt.Errorf("%w: encode research trial ledger: %v", ErrInvalidExperiment, err)
	}
	sum := sha256.Sum256(encoded)
	return MultipleTestingEvidence{
		TrialsConsidered:         candidateCount,
		SuccessfulTrials:         successful,
		FailedTrials:             failed,
		SelectionMetric:          metric,
		TrialLedgerFingerprint:   hex.EncodeToString(sum[:]),
		SelectionWindow:          protocol.Development.Range,
		EvaluationWindow:         protocol.Validation.Range,
		FinalTestWindow:          protocol.FinalTest.Range,
		FinalTestUntouched:       true,
		SourceFamilies:           sourceFamilies,
		SourceFamilyFingerprints: familyFingerprints,
		MissingSourceFamilies:    missing,
	}, nil
}

func containsString(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}
