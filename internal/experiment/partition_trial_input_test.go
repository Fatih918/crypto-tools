package experiment

import (
	"testing"

	"github.com/Fatih918/crypto-tools/internal/backtest"
)

func TestBuildPartitionTrialInputsCreatesOnlyTrainAndValidation(t *testing.T) {
	plan, split, _, _ := selectionFixture(t)
	before := plan.BaseInput.Range
	inputs, err := BuildPartitionTrialInputs(plan, split)
	if err != nil {
		t.Fatalf("build partition trial inputs: %v", err)
	}
	if want := plan.TrialCount * 2; len(inputs) != want {
		t.Fatalf("input count = %d, want %d", len(inputs), want)
	}

	expectedPartitions := []PartitionName{PartitionTrain, PartitionValidation}
	for partitionIndex, partitionName := range expectedPartitions {
		for trialIndex, trial := range plan.Trials {
			got := inputs[partitionIndex*plan.TrialCount+trialIndex]
			if got.Partition != partitionName || got.TrialID != trial.ID || got.Ordinal != trial.Ordinal {
				t.Fatalf("unexpected input identity at [%d]: %+v", partitionIndex*plan.TrialCount+trialIndex, got)
			}
			if got.Input.Range != split.Partitions[partitionIndex].UsableRange {
				t.Fatalf("%s input range = %+v, want %+v", partitionName, got.Input.Range, split.Partitions[partitionIndex].UsableRange)
			}
			expected, err := plan.InputForTrial(trial.Ordinal)
			if err != nil {
				t.Fatal(err)
			}
			expected.Range = split.Partitions[partitionIndex].UsableRange
			expectedFingerprint, err := backtest.FingerprintBacktestInput(expected)
			if err != nil {
				t.Fatal(err)
			}
			if got.InputFingerprint != expectedFingerprint {
				t.Fatalf("%s trial %d fingerprint mismatch", partitionName, trial.Ordinal)
			}
			if string(got.Input.Strategy.Parameters) != string(trial.Parameters) {
				t.Fatalf("%s trial %d parameters changed", partitionName, trial.Ordinal)
			}
		}
	}
	if plan.BaseInput.Range != before {
		t.Fatal("building partition inputs mutated the immutable plan")
	}
	for _, input := range inputs {
		if input.Partition == PartitionTest {
			t.Fatal("test partition input must never be constructed")
		}
	}
}

func TestBuildPartitionTrialInputsRejectsMismatchedDataset(t *testing.T) {
	plan, split, _, _ := selectionFixture(t)
	split.DatasetFingerprint = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	split.Fingerprint, _ = fingerprintLeakageSafeSplit(split)
	if _, err := BuildPartitionTrialInputs(plan, split); err == nil {
		t.Fatal("dataset-mismatched split accepted")
	}
}

func TestBuildPartitionTrialInputsRejectsInvalidPartitionCandleCounts(t *testing.T) {
	plan, split, _, _ := selectionFixture(t)
	split.Partitions[0].CandleCount++
	split.Fingerprint, _ = fingerprintLeakageSafeSplit(split)
	if _, err := BuildPartitionTrialInputs(plan, split); err == nil {
		t.Fatal("non-reconciling partition candle count accepted")
	}
}

func TestBuildPartitionTrialInputsPreservesExecutionAssumptions(t *testing.T) {
	plan, split, _, _ := selectionFixture(t)
	inputs, err := BuildPartitionTrialInputs(plan, split)
	if err != nil {
		t.Fatal(err)
	}
	for _, got := range inputs {
		if got.Input.Execution != plan.BaseInput.Execution ||
			got.Input.Portfolio != plan.BaseInput.Portfolio ||
			got.Input.TradingCosts != plan.BaseInput.TradingCosts ||
			got.Input.CarryCosts != plan.BaseInput.CarryCosts ||
			got.Input.Performance != plan.BaseInput.Performance ||
			got.Input.EngineVersion != plan.BaseInput.EngineVersion {
			t.Fatalf("%s trial %d changed execution assumptions", got.Partition, got.Ordinal)
		}
	}
}
