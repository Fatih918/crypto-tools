package experiment

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/Fatih918/crypto-tools/internal/backtest"
)

const SensitivityCandidateSampleEvidenceSchemaVersion = 1

// SensitivityCandidateSampleEvidence binds realized-trade sample validation
// to one immutable M15 sensitivity candidate execution and its M13 result.
// It deliberately reuses the M14 leakage-safe split contract; it does not
// create a second sample-validation policy.
type SensitivityCandidateSampleEvidence struct {
	SchemaVersion                int                    `json:"schema_version"`
	ExperimentID                 string                 `json:"experiment_id"`
	SensitivityFingerprint       string                 `json:"sensitivity_fingerprint"`
	CandidateID                  string                 `json:"candidate_id"`
	ExecutionID                  string                 `json:"execution_id"`
	RunID                        string                 `json:"run_id"`
	InputFingerprint             string                 `json:"input_fingerprint"`
	ResultFingerprint            string                 `json:"result_fingerprint"`
	DatasetFingerprint           string                 `json:"dataset_fingerprint"`
	LeakageSafeSplitFingerprint  string                 `json:"leakage_safe_split_fingerprint"`
	Windows                      []SampleWindow         `json:"sample_windows"`
	Validation                   SampleWindowValidation `json:"validation"`
	Fingerprint                  string                 `json:"fingerprint"`
}

// BuildSensitivityCandidateSampleEvidence derives all sample windows from the
// persisted M13 simulation. Caller-provided counts or sample IDs are never
// accepted. The candidate input must be the exact validation-range manifest.
func BuildSensitivityCandidateSampleEvidence(
	experimentID string,
	sensitivity ParameterSensitivityPlan,
	manifest SensitivityCandidateExecutionManifest,
	split LeakageSafeSplit,
	simulation backtest.PortfolioSimulationResult,
	resultFingerprint string,
) (SensitivityCandidateSampleEvidence, error) {
	if strings.TrimSpace(experimentID) != experimentID || experimentID == "" ||
		!validSensitivityDigest(sensitivity.Fingerprint) ||
		!validSensitivityDigest(manifest.Fingerprint) ||
		!validSensitivityDigest(manifest.InputFingerprint) ||
		!validSensitivityDigest(resultFingerprint) {
		return SensitivityCandidateSampleEvidence{}, fmt.Errorf("%w: canonical experiment and source fingerprints are required", ErrInvalidExperiment)
	}
	if manifest.SchemaVersion != SensitivityCandidateExecutionManifestSchemaVersion ||
		manifest.SensitivityFingerprint != sensitivity.Fingerprint ||
		manifest.CandidateID == "" || manifest.ExecutionID == "" ||
		manifest.DatasetFingerprint != sensitivity.DatasetFingerprint ||
		manifest.InputFingerprint == "" || manifest.Input.Range != manifest.ValidationRange ||
		manifest.ValidationRange != sensitivity.ValidationRange {
		return SensitivityCandidateSampleEvidence{}, fmt.Errorf("%w: candidate manifest identity or validation range mismatch", ErrInvalidExperiment)
	}
	manifestFingerprint, err := fingerprintSensitivityCandidateExecutionManifest(manifest)
	if err != nil || manifestFingerprint != manifest.Fingerprint {
		return SensitivityCandidateSampleEvidence{}, fmt.Errorf("%w: candidate execution manifest fingerprint mismatch", ErrInvalidExperiment)
	}
	inputFingerprint, err := backtest.FingerprintBacktestInput(manifest.Input)
	if err != nil || inputFingerprint != manifest.InputFingerprint {
		return SensitivityCandidateSampleEvidence{}, fmt.Errorf("%w: candidate execution input fingerprint mismatch", ErrInvalidExperiment)
	}
	candidateFound := false
	for _, candidate := range sensitivity.Candidates {
		if candidate.ID == manifest.CandidateID &&
			candidate.InputFingerprint == manifest.InputFingerprint {
			candidateFound = true
			break
		}
	}
	if !candidateFound {
		return SensitivityCandidateSampleEvidence{}, fmt.Errorf("%w: candidate manifest is not a member of the immutable sensitivity plan", ErrInvalidExperiment)
	}
	if err := validateLeakageSafeSplit(split); err != nil {
		return SensitivityCandidateSampleEvidence{}, fmt.Errorf("%w: leakage-safe split: %v", ErrInvalidExperiment, err)
	}
	if split.DatasetFingerprint != manifest.DatasetFingerprint {
		return SensitivityCandidateSampleEvidence{}, fmt.Errorf("%w: candidate dataset differs from leakage-safe split", ErrInvalidExperiment)
	}
	validationRangeMatches := false
	for _, partition := range split.Partitions {
		if partition.Name == PartitionValidation &&
			partition.UsableRange == manifest.ValidationRange {
			validationRangeMatches = true
		}
	}
	if !validationRangeMatches {
		return SensitivityCandidateSampleEvidence{}, fmt.Errorf("%w: candidate range is not the immutable validation usable range", ErrInvalidExperiment)
	}
	if simulation.RunID == "" || simulation.DatasetFingerprint != manifest.DatasetFingerprint {
		return SensitivityCandidateSampleEvidence{}, fmt.Errorf("%w: M13 result run or dataset binding mismatch", ErrInvalidExperiment)
	}
	if err := simulation.Validate(); err != nil {
		return SensitivityCandidateSampleEvidence{}, fmt.Errorf("%w: invalid M13 simulation: %v", ErrInvalidExperiment, err)
	}
	windows, err := BuildTradeSampleWindows(split, simulation)
	if err != nil {
		return SensitivityCandidateSampleEvidence{}, fmt.Errorf("%w: reconstruct candidate trade samples: %v", ErrInvalidExperiment, err)
	}
	for _, window := range windows {
		if window.Partition != PartitionValidation {
			return SensitivityCandidateSampleEvidence{}, fmt.Errorf("%w: candidate M13 result contains a realized trade outside validation partition", ErrInvalidExperiment)
		}
	}
	validation, err := ValidateSampleWindows(split, windows)
	if err != nil {
		return SensitivityCandidateSampleEvidence{}, fmt.Errorf("%w: validate candidate trade samples: %v", ErrInvalidExperiment, err)
	}
	artifact := SensitivityCandidateSampleEvidence{
		SchemaVersion: SensitivityCandidateSampleEvidenceSchemaVersion,
		ExperimentID: experimentID, SensitivityFingerprint: sensitivity.Fingerprint,
		CandidateID: manifest.CandidateID, ExecutionID: manifest.ExecutionID,
		RunID: simulation.RunID, InputFingerprint: manifest.InputFingerprint,
		ResultFingerprint: resultFingerprint, DatasetFingerprint: manifest.DatasetFingerprint,
		LeakageSafeSplitFingerprint: split.Fingerprint, Windows: windows, Validation: validation,
	}
	fingerprint, err := fingerprintSensitivityCandidateSampleEvidence(artifact)
	if err != nil {
		return SensitivityCandidateSampleEvidence{}, fmt.Errorf("%w: fingerprint candidate sample evidence: %v", ErrInvalidExperiment, err)
	}
	artifact.Fingerprint = fingerprint
	return artifact, nil
}

// ValidateSensitivityCandidateSampleEvidence fully reconstructs the artifact
// from its immutable manifest, split, and M13 result.
func ValidateSensitivityCandidateSampleEvidence(
	got SensitivityCandidateSampleEvidence,
	sensitivity ParameterSensitivityPlan,
	manifest SensitivityCandidateExecutionManifest,
	split LeakageSafeSplit,
	simulation backtest.PortfolioSimulationResult,
) error {
	expected, err := BuildSensitivityCandidateSampleEvidence(got.ExperimentID, sensitivity, manifest, split, simulation, got.ResultFingerprint)
	if err != nil {
		return err
	}
	if got.Fingerprint == "" || got.Fingerprint != expected.Fingerprint {
		return fmt.Errorf("%w: candidate sample evidence fingerprint mismatch", ErrInvalidExperiment)
	}
	actual, err := json.Marshal(got)
	if err != nil {
		return fmt.Errorf("%w: encode candidate sample evidence: %v", ErrInvalidExperiment, err)
	}
	canonical, err := json.Marshal(expected)
	if err != nil {
		return fmt.Errorf("%w: encode reconstructed candidate sample evidence: %v", ErrInvalidExperiment, err)
	}
	if string(actual) != string(canonical) {
		return fmt.Errorf("%w: candidate sample evidence differs from M13 reconstruction", ErrInvalidExperiment)
	}
	return nil
}

func fingerprintSensitivityCandidateSampleEvidence(artifact SensitivityCandidateSampleEvidence) (string, error) {
	artifact.Fingerprint = ""
	encoded, err := json.Marshal(artifact)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:]), nil
}
