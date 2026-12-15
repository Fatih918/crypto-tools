package experiment

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"time"

	"github.com/Fatih918/crypto-tools/internal/backtest"
)

const PartitionExecutionSchemaVersion = 1

// PartitionExecution is the immutable identity of one candidate evaluated on
// one leakage-safe research partition. It is deliberately distinct from Trial:
// a candidate has one Trial identity but separate train and validation runs.
type PartitionExecution struct {
	SchemaVersion      int                      `json:"schema_version"`
	ID                 string                   `json:"id"`
	TrialID            string                   `json:"trial_id"`
	Partition          PartitionName            `json:"partition"`
	PlanFingerprint    string                   `json:"plan_fingerprint"`
	DatasetFingerprint string                   `json:"dataset_fingerprint"`
	SplitFingerprint   string                   `json:"split_fingerprint"`
	InputFingerprint   string                   `json:"input_fingerprint"`
	Range              backtest.EvaluationRange `json:"range"`
	CandleCount        int64                    `json:"candle_count"`
}

// BuildPartitionExecution reconstructs a trial's exact M13 input, narrows only
// its evaluation range to the selected leakage-safe partition, and derives a
// stable execution identity. Test is intentionally not an executable
// selection partition; it is reserved for the later untouched evaluation.
func BuildPartitionExecution(
	plan Plan,
	trialID string,
	split LeakageSafeSplit,
	partitionName PartitionName,
) (PartitionExecution, backtest.BacktestReproducibilityInput, error) {
	if partitionName != PartitionTrain && partitionName != PartitionValidation {
		return PartitionExecution{}, backtest.BacktestReproducibilityInput{},
			fmt.Errorf("%w: partition %q is not eligible for train/validation selection execution", ErrInvalidExperiment, partitionName)
	}
	if err := validatePartitionExecutionSplit(plan, split); err != nil {
		return PartitionExecution{}, backtest.BacktestReproducibilityInput{}, err
	}

	var selected *Trial
	for i := range plan.Trials {
		if plan.Trials[i].ID == trialID {
			if selected != nil {
				return PartitionExecution{}, backtest.BacktestReproducibilityInput{},
					fmt.Errorf("%w: duplicate trial ID %q", ErrInvalidExperiment, trialID)
			}
			selected = &plan.Trials[i]
		}
	}
	if selected == nil {
		return PartitionExecution{}, backtest.BacktestReproducibilityInput{},
			fmt.Errorf("%w: trial %q does not belong to the immutable plan", ErrInvalidExperiment, trialID)
	}

	input, err := plan.InputForTrial(selected.Ordinal)
	if err != nil {
		return PartitionExecution{}, backtest.BacktestReproducibilityInput{}, err
	}
	var selectedPartition *LeakageSafePartition
	for i := range split.Partitions {
		if split.Partitions[i].Name == partitionName {
			selectedPartition = &split.Partitions[i]
			break
		}
	}
	if selectedPartition == nil {
		return PartitionExecution{}, backtest.BacktestReproducibilityInput{},
			fmt.Errorf("%w: partition %q is missing", ErrInvalidExperiment, partitionName)
	}

	input.Range = selectedPartition.UsableRange
	// Keep the immutable full-dataset range alongside the narrowed execution
	// range. The worker verifies the parent fingerprint against the complete
	// source snapshot, then exposes only this partition's candles to strategy
	// and portfolio execution.
	sourceRange := plan.BaseInput.Range
	input.Dataset.SourceRange = &sourceRange
	if err := input.Validate(); err != nil {
		return PartitionExecution{}, backtest.BacktestReproducibilityInput{},
			fmt.Errorf("%w: partition-scoped M13 input: %v", ErrInvalidExperiment, err)
	}
	inputFingerprint, err := backtest.FingerprintBacktestInput(input)
	if err != nil {
		return PartitionExecution{}, backtest.BacktestReproducibilityInput{},
			fmt.Errorf("%w: fingerprint partition-scoped M13 input: %v", ErrInvalidExperiment, err)
	}

	identityPayload := struct {
		SchemaVersion      int           `json:"schema_version"`
		PlanFingerprint    string        `json:"plan_fingerprint"`
		TrialID            string        `json:"trial_id"`
		Partition          PartitionName `json:"partition"`
		DatasetFingerprint string        `json:"dataset_fingerprint"`
		SplitFingerprint   string        `json:"split_fingerprint"`
		InputFingerprint   string        `json:"input_fingerprint"`
	}{
		PartitionExecutionSchemaVersion, plan.Fingerprint, trialID, partitionName,
		plan.DatasetFingerprint, split.Fingerprint, inputFingerprint,
	}
	encoded, err := json.Marshal(identityPayload)
	if err != nil {
		return PartitionExecution{}, backtest.BacktestReproducibilityInput{},
			fmt.Errorf("%w: encode partition execution identity: %v", ErrInvalidExperiment, err)
	}
	sum := sha256.Sum256(encoded)
	digest := hex.EncodeToString(sum[:])
	execution := PartitionExecution{
		SchemaVersion:      PartitionExecutionSchemaVersion,
		ID:                 "partition_" + digest,
		TrialID:            trialID,
		Partition:          partitionName,
		PlanFingerprint:    plan.Fingerprint,
		DatasetFingerprint: plan.DatasetFingerprint,
		SplitFingerprint:   split.Fingerprint,
		InputFingerprint:   inputFingerprint,
		Range:              selectedPartition.UsableRange,
		CandleCount:        selectedPartition.CandleCount,
	}
	return execution, input, nil
}

func validatePartitionExecutionSplit(plan Plan, split LeakageSafeSplit) error {
	if plan.SchemaVersion != ExperimentSchemaVersion || plan.Fingerprint == "" ||
		plan.DatasetFingerprint == "" || plan.BaseInput.Dataset.Fingerprint != plan.DatasetFingerprint {
		return fmt.Errorf("%w: immutable experiment plan identity is incomplete", ErrInvalidExperiment)
	}
	if err := plan.Limits.Validate(); err != nil {
		return fmt.Errorf("%w: plan resource limits: %v", ErrInvalidExperiment, err)
	}
	if err := split.Policy.Validate(); err != nil {
		return fmt.Errorf("%w: split policy: %v", ErrInvalidExperiment, err)
	}
	if split.SchemaVersion != LeakageSafeSplitSchemaVersion || len(split.Partitions) != 3 ||
		split.DatasetFingerprint != plan.DatasetFingerprint ||
		split.SourceSplit == "" || len(split.SourceSplit) != sha256.Size*2 {
		return fmt.Errorf("%w: leakage-safe split identity does not match experiment plan", ErrInvalidExperiment)
	}
	if _, err := hex.DecodeString(split.SourceSplit); err != nil {
		return fmt.Errorf("%w: source split fingerprint is invalid", ErrInvalidExperiment)
	}
	expectedFingerprint, err := fingerprintLeakageSafeSplit(split)
	if err != nil || split.Fingerprint == "" || split.Fingerprint != expectedFingerprint {
		return fmt.Errorf("%w: leakage-safe split fingerprint mismatch", ErrInvalidExperiment)
	}
	if split.Partitions[0].Name != PartitionTrain ||
		split.Partitions[1].Name != PartitionValidation ||
		split.Partitions[2].Name != PartitionTest {
		return fmt.Errorf("%w: leakage-safe partitions must be ordered train, validation, test", ErrInvalidExperiment)
	}
	if !split.Partitions[0].SourceRange.Start.Equal(plan.BaseInput.Range.Start) ||
		!split.Partitions[2].SourceRange.End.Equal(plan.BaseInput.Range.End) {
		return fmt.Errorf("%w: split source range does not match immutable plan range", ErrInvalidExperiment)
	}
	for i := range split.Partitions {
		partition := split.Partitions[i]
		if err := partition.SourceRange.Validate(); err != nil {
			return fmt.Errorf("%w: partition %s source range: %v", ErrInvalidExperiment, partition.Name, err)
		}
		if err := partition.UsableRange.Validate(); err != nil {
			return fmt.Errorf("%w: partition %s usable range: %v", ErrInvalidExperiment, partition.Name, err)
		}
		if partition.UsableRange.Start.Before(partition.SourceRange.Start) ||
			partition.UsableRange.End.After(partition.SourceRange.End) ||
			partition.CandleCount <= 0 || partition.CandleCount > plan.Limits.MaxCandlesPerTrial {
			return fmt.Errorf("%w: partition %s usable range or candle count is invalid", ErrInvalidExperiment, partition.Name)
		}
		if len(partition.ScopeCandleCounts) != len(plan.BaseInput.Scopes) {
			return fmt.Errorf("%w: partition %s scope candle counts are incomplete", ErrInvalidExperiment, partition.Name)
		}
		if err := validatePartitionScopeCounts(partition, plan.BaseInput.Scopes); err != nil {
			return fmt.Errorf("%w: partition %s: %v", ErrInvalidExperiment, partition.Name, err)
		}
	}
	for i := 0; i < 2; i++ {
		if !split.Partitions[i].SourceRange.End.Equal(split.Partitions[i+1].SourceRange.Start) {
			return fmt.Errorf("%w: chronological source partitions are not contiguous", ErrInvalidExperiment)
		}
		if split.Partitions[i].UsableRange.End.After(split.Partitions[i+1].UsableRange.Start) {
			return fmt.Errorf("%w: leakage-safe usable partitions overlap", ErrInvalidExperiment)
		}
	}
	return nil
}

func validatePartitionScopeCounts(partition LeakageSafePartition, expectedScopes []backtest.InstrumentScope) error {
	expected := make(map[string]struct{}, len(expectedScopes))
	for _, scope := range expectedScopes {
		encoded, err := json.Marshal(scope)
		if err != nil {
			return err
		}
		expected[string(encoded)] = struct{}{}
	}
	seen := make(map[string]struct{}, len(partition.ScopeCandleCounts))
	var total int64
	for _, item := range partition.ScopeCandleCounts {
		encoded, err := json.Marshal(item.Scope)
		if err != nil {
			return err
		}
		key := string(encoded)
		if _, duplicate := seen[key]; duplicate || item.Count <= 0 {
			return fmt.Errorf("duplicate scope or non-positive candle count")
		}
		if _, exists := expected[key]; !exists {
			return fmt.Errorf("scope is not part of the immutable experiment input")
		}
		seen[key] = struct{}{}
		seconds, err := timeframeSeconds(item.Scope.Timeframe)
		if err != nil {
			return err
		}
		duration := partition.UsableRange.End.Sub(partition.UsableRange.Start)
		interval := time.Duration(seconds) * time.Second
		if duration <= 0 || duration%interval != 0 || int64(duration/interval) != item.Count {
			return fmt.Errorf("scope %s candle count does not match usable range", item.Scope.Timeframe)
		}
		total += item.Count
	}
	if len(seen) != len(expected) {
		return fmt.Errorf("scope set does not match immutable experiment input")
	}
	if total != partition.CandleCount {
		return fmt.Errorf("aggregate candle count does not match scope counts")
	}
	return nil
}
