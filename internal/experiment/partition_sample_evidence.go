package experiment

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/Fatih918/crypto-tools/internal/backtest"
)

const PartitionSampleEvidenceSchemaVersion = 1

// PartitionSampleEvidence binds realized trade samples and their leakage
// validation to one exact successful train/validation partition execution.
// The original M13 result remains authoritative; this is a reproducible
// provenance artifact, not a second copy of portfolio accounting.
type PartitionSampleEvidence struct {
	SchemaVersion      int                    `json:"schema_version"`
	ExperimentID       string                 `json:"experiment_id"`
	ExecutionID        string                 `json:"partition_execution_id"`
	TrialID            string                 `json:"trial_id"`
	Partition          PartitionName          `json:"partition"`
	RunID              string                 `json:"run_id"`
	AttemptNumber      int                    `json:"attempt_number"`
	CompletedAt        time.Time              `json:"completed_at"`
	PlanFingerprint    string                 `json:"plan_fingerprint"`
	ResultFingerprint  string                 `json:"result_fingerprint"`
	InputFingerprint   string                 `json:"input_fingerprint"`
	DatasetFingerprint string                 `json:"dataset_fingerprint"`
	SplitFingerprint   string                 `json:"leakage_safe_split_fingerprint"`
	Windows            []SampleWindow         `json:"sample_windows"`
	Validation         SampleWindowValidation `json:"validation"`
	Fingerprint        string                 `json:"fingerprint"`
}

// BuildPartitionSampleEvidence reconstructs sample provenance exclusively
// from a successful, persisted M13 simulation result. The partition event is
// the authority for the run/result binding; the execution identity is the
// authority for trial, partition, input, dataset, and split scope.
func BuildPartitionSampleEvidence(
	experimentID string,
	execution PartitionExecution,
	event PartitionExecutionEvent,
	split LeakageSafeSplit,
	simulation backtest.PortfolioSimulationResult,
) (PartitionSampleEvidence, error) {
	if strings.TrimSpace(experimentID) != experimentID || experimentID == "" ||
		strings.TrimSpace(execution.ID) != execution.ID || execution.ID == "" ||
		strings.TrimSpace(execution.TrialID) != execution.TrialID || execution.TrialID == "" {
		return PartitionSampleEvidence{}, fmt.Errorf("%w: canonical experiment, execution, and trial identities are required", ErrInvalidExperiment)
	}
	if execution.SchemaVersion != PartitionExecutionSchemaVersion ||
		(execution.Partition != PartitionTrain && execution.Partition != PartitionValidation) {
		return PartitionSampleEvidence{}, fmt.Errorf("%w: only versioned train/validation executions can produce selection evidence", ErrInvalidExperiment)
	}
	if event.Type != "succeeded" || event.AttemptNumber <= 0 || event.OccurredAt.IsZero() ||
		event.OccurredAt.IsZero() || strings.TrimSpace(event.BacktestRunID) == "" ||
		event.BacktestRunID != simulation.RunID || !validSHA256Fingerprint(event.ResultFingerprint) {
		return PartitionSampleEvidence{}, fmt.Errorf("%w: evidence requires the exact successful partition event and M13 run", ErrInvalidExperiment)
	}
	_, eventOffset := event.OccurredAt.Zone()
	if eventOffset != 0 {
		return PartitionSampleEvidence{}, fmt.Errorf("%w: successful partition event timestamp must represent UTC", ErrInvalidExperiment)
	}
	event.OccurredAt = event.OccurredAt.UTC()

	if !validSHA256Fingerprint(execution.PlanFingerprint) ||
		execution.DatasetFingerprint != split.DatasetFingerprint ||
		execution.SplitFingerprint != split.Fingerprint ||
		!validSHA256Fingerprint(execution.InputFingerprint) {
		return PartitionSampleEvidence{}, fmt.Errorf("%w: partition execution does not match the leakage-safe dataset/split identity", ErrInvalidExperiment)
	}
	if err := validateLeakageSafeSplit(split); err != nil {
		return PartitionSampleEvidence{}, fmt.Errorf("%w: invalid leakage-safe split: %v", ErrInvalidExperiment, err)
	}
	var selected *LeakageSafePartition
	for i := range split.Partitions {
		if split.Partitions[i].Name == execution.Partition {
			selected = &split.Partitions[i]
			break
		}
	}
	if selected == nil || !execution.Range.Start.Equal(selected.UsableRange.Start) ||
		!execution.Range.End.Equal(selected.UsableRange.End) {
		return PartitionSampleEvidence{}, fmt.Errorf("%w: execution range differs from its leakage-safe usable range", ErrInvalidExperiment)
	}
	if simulation.DatasetFingerprint != execution.DatasetFingerprint {
		return PartitionSampleEvidence{}, fmt.Errorf("%w: M13 result dataset fingerprint differs from partition execution", ErrInvalidExperiment)
	}
	if err := simulation.Validate(); err != nil {
		return PartitionSampleEvidence{}, fmt.Errorf("%w: invalid M13 simulation: %v", ErrInvalidExperiment, err)
	}

	windows, err := BuildTradeSampleWindows(split, simulation)
	if err != nil {
		return PartitionSampleEvidence{}, fmt.Errorf("%w: reconstruct M13 trade sample windows: %v", ErrInvalidExperiment, err)
	}
	for _, window := range windows {
		if window.Partition != execution.Partition {
			return PartitionSampleEvidence{}, fmt.Errorf("%w: M13 run %q contains a realized trade assigned to %q, expected %q", ErrInvalidExperiment, simulation.RunID, window.Partition, execution.Partition)
		}
	}
	validation, err := ValidateSampleWindows(split, windows)
	if err != nil {
		return PartitionSampleEvidence{}, fmt.Errorf("%w: validate reconstructed sample windows: %v", ErrInvalidExperiment, err)
	}
	artifact := PartitionSampleEvidence{
		SchemaVersion: PartitionSampleEvidenceSchemaVersion,
		ExperimentID:  experimentID, ExecutionID: execution.ID, TrialID: execution.TrialID,
		Partition: execution.Partition, RunID: simulation.RunID,
		AttemptNumber: event.AttemptNumber, CompletedAt: event.OccurredAt,
		PlanFingerprint:   execution.PlanFingerprint,
		ResultFingerprint: event.ResultFingerprint, InputFingerprint: execution.InputFingerprint,
		DatasetFingerprint: execution.DatasetFingerprint, SplitFingerprint: execution.SplitFingerprint,
		Windows: windows, Validation: validation,
	}
	fingerprint, err := fingerprintPartitionSampleEvidence(artifact)
	if err != nil {
		return PartitionSampleEvidence{}, fmt.Errorf("%w: fingerprint partition sample evidence: %v", ErrInvalidExperiment, err)
	}
	artifact.Fingerprint = fingerprint
	return artifact, nil
}

// ValidatePartitionSampleEvidence replays the complete derivation against the
// immutable execution, successful lifecycle event, split, and M13 result.
func ValidatePartitionSampleEvidence(
	artifact PartitionSampleEvidence,
	execution PartitionExecution,
	event PartitionExecutionEvent,
	split LeakageSafeSplit,
	simulation backtest.PortfolioSimulationResult,
) error {
	expected, err := BuildPartitionSampleEvidence(artifact.ExperimentID, execution, event, split, simulation)
	if err != nil {
		return err
	}
	if artifact.Fingerprint == "" || artifact.Fingerprint != expected.Fingerprint {
		return fmt.Errorf("%w: partition sample evidence fingerprint mismatch", ErrInvalidExperiment)
	}
	encoded, err := json.Marshal(artifact)
	if err != nil {
		return fmt.Errorf("%w: encode partition sample evidence: %v", ErrInvalidExperiment, err)
	}
	expectedEncoded, err := json.Marshal(expected)
	if err != nil {
		return fmt.Errorf("%w: encode expected partition sample evidence: %v", ErrInvalidExperiment, err)
	}
	if string(encoded) != string(expectedEncoded) {
		return fmt.Errorf("%w: partition sample evidence differs from reconstructed M13 provenance", ErrInvalidExperiment)
	}
	return nil
}

func fingerprintPartitionSampleEvidence(artifact PartitionSampleEvidence) (string, error) {
	payload := struct {
		SchemaVersion      int                    `json:"schema_version"`
		ExperimentID       string                 `json:"experiment_id"`
		ExecutionID        string                 `json:"partition_execution_id"`
		TrialID            string                 `json:"trial_id"`
		Partition          PartitionName          `json:"partition"`
		RunID              string                 `json:"run_id"`
		AttemptNumber      int                    `json:"attempt_number"`
		CompletedAt        time.Time              `json:"completed_at"`
		PlanFingerprint    string                 `json:"plan_fingerprint"`
		ResultFingerprint  string                 `json:"result_fingerprint"`
		InputFingerprint   string                 `json:"input_fingerprint"`
		DatasetFingerprint string                 `json:"dataset_fingerprint"`
		SplitFingerprint   string                 `json:"leakage_safe_split_fingerprint"`
		Windows            []SampleWindow         `json:"sample_windows"`
		Validation         SampleWindowValidation `json:"validation"`
	}{
		artifact.SchemaVersion, artifact.ExperimentID, artifact.ExecutionID,
		artifact.TrialID, artifact.Partition, artifact.RunID, artifact.AttemptNumber,
		artifact.CompletedAt, artifact.PlanFingerprint, artifact.ResultFingerprint,
		artifact.InputFingerprint, artifact.DatasetFingerprint, artifact.SplitFingerprint,
		artifact.Windows, artifact.Validation,
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:]), nil
}

func validSHA256Fingerprint(value string) bool {
	decoded, err := hex.DecodeString(value)
	return err == nil && len(decoded) == sha256.Size && strings.ToLower(value) == value
}
