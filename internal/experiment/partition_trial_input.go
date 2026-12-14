package experiment

import (
	"fmt"

	"github.com/Fatih918/crypto-tools/internal/backtest"
)

// PartitionTrialInput is an immutable, reproducible M13 input for one
// experiment trial and one leakage-safe train or validation partition.
type PartitionTrialInput struct {
	Partition        PartitionName                         `json:"partition"`
	TrialID          string                                `json:"trial_id"`
	Ordinal          int                                   `json:"ordinal"`
	Input            backtest.BacktestReproducibilityInput `json:"input"`
	InputFingerprint string                                `json:"input_fingerprint"`
}

// BuildPartitionTrialInputs derives train and validation inputs from the
// immutable plan. It never constructs a test-partition input.
func BuildPartitionTrialInputs(plan Plan, split LeakageSafeSplit) ([]PartitionTrialInput, error) {
	if err := validatePlanForSelection(plan); err != nil {
		return nil, fmt.Errorf("%w: experiment plan: %v", ErrInvalidExperiment, err)
	}
	if err := validateLeakageSafeSplit(split); err != nil {
		return nil, fmt.Errorf("%w: leakage-safe split: %v", ErrInvalidExperiment, err)
	}
	if split.DatasetFingerprint != plan.DatasetFingerprint {
		return nil, fmt.Errorf("%w: split dataset does not match experiment plan", ErrInvalidExperiment)
	}
	if !split.Partitions[0].SourceRange.Start.Equal(plan.BaseInput.Range.Start) ||
		!split.Partitions[len(split.Partitions)-1].SourceRange.End.Equal(plan.BaseInput.Range.End) {
		return nil, fmt.Errorf("%w: split source range does not match experiment plan", ErrInvalidExperiment)
	}

	const executablePartitions = 2 // train and validation; test is deliberately excluded.
	if len(plan.Trials) > HardMaxTrials {
		return nil, fmt.Errorf("%w: trial count exceeds hard limit", ErrExperimentTooLarge)
	}
	result := make([]PartitionTrialInput, 0, len(plan.Trials)*executablePartitions)
	for partitionIndex := 0; partitionIndex < executablePartitions; partitionIndex++ {
		partition := split.Partitions[partitionIndex]
		if partition.Name != PartitionTrain && partition.Name != PartitionValidation {
			return nil, fmt.Errorf("%w: unsupported executable partition %q", ErrInvalidExperiment, partition.Name)
		}
		if partition.CandleCount <= 0 || partition.CandleCount > plan.Limits.MaxCandlesPerTrial {
			return nil, fmt.Errorf("%w: %s partition candle count is outside plan bounds", ErrExperimentTooLarge, partition.Name)
		}
		var scopedCount int64
		for _, item := range partition.ScopeCandleCounts {
			if item.Count <= 0 || item.Count > plan.Limits.MaxCandlesPerTrial-scopedCount {
				return nil, fmt.Errorf("%w: %s partition scope candle counts are invalid", ErrExperimentTooLarge, partition.Name)
			}
			scopedCount += item.Count
		}
		if scopedCount != partition.CandleCount {
			return nil, fmt.Errorf("%w: %s partition candle counts do not reconcile", ErrInvalidExperiment, partition.Name)
		}

		for _, trial := range plan.Trials {
			input, err := plan.InputForTrial(trial.Ordinal)
			if err != nil {
				return nil, fmt.Errorf("%w: reconstruct trial %q: %v", ErrInvalidExperiment, trial.ID, err)
			}
			input.Range = partition.UsableRange
			if err := input.Validate(); err != nil {
				return nil, fmt.Errorf("%w: %s trial %q input: %v", ErrInvalidExperiment, partition.Name, trial.ID, err)
			}
			fingerprint, err := backtest.FingerprintBacktestInput(input)
			if err != nil {
				return nil, fmt.Errorf("%w: fingerprint %s trial %q input: %v", ErrInvalidExperiment, partition.Name, trial.ID, err)
			}
			result = append(result, PartitionTrialInput{
				Partition: partition.Name, TrialID: trial.ID, Ordinal: trial.Ordinal,
				Input: input, InputFingerprint: fingerprint,
			})
		}
	}
	return result, nil
}
