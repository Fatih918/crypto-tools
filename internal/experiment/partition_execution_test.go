package experiment

import (
	"strings"
	"testing"
	"time"
)

func partitionTestPlan(t *testing.T) Plan {
	t.Helper()
	input := validExperimentInput(t)
	plan, err := BuildPlan(experimentDefinition(), input, validGrid(), 744, DefaultResourceLimits())
	if err != nil {
		t.Fatalf("build plan: %v", err)
	}
	return plan
}

func partitionTestSplit(t *testing.T, plan Plan) LeakageSafeSplit {
	t.Helper()
	chronological, err := BuildChronologicalSplit(plan.DatasetFingerprint, plan.BaseInput.Range,
		plan.BaseInput.Scopes, DefaultSplitRatios())
	if err != nil {
		t.Fatalf("build chronological split: %v", err)
	}
	split, err := ApplyPurgeEmbargo(chronological, PurgeEmbargoPolicy{
		PurgeDuration: time.Hour, EmbargoDuration: time.Hour,
	})
	if err != nil {
		t.Fatalf("apply purge/embargo: %v", err)
	}
	return split
}

func TestBuildPartitionExecutionCreatesDistinctDeterministicTrainAndValidationRuns(t *testing.T) {
	plan := partitionTestPlan(t)
	split := partitionTestSplit(t, plan)
	trial := plan.Trials[0]

	train, trainInput, err := BuildPartitionExecution(plan, trial.ID, split, PartitionTrain)
	if err != nil {
		t.Fatalf("build train execution: %v", err)
	}
	trainAgain, _, err := BuildPartitionExecution(plan, trial.ID, split, PartitionTrain)
	if err != nil {
		t.Fatalf("rebuild train execution: %v", err)
	}
	validation, validationInput, err := BuildPartitionExecution(plan, trial.ID, split, PartitionValidation)
	if err != nil {
		t.Fatalf("build validation execution: %v", err)
	}

	if train.ID != trainAgain.ID || train.InputFingerprint != trainAgain.InputFingerprint {
		t.Fatal("same immutable train inputs did not produce a deterministic identity")
	}
	if train.ID == validation.ID || train.InputFingerprint == validation.InputFingerprint {
		t.Fatal("train and validation executions share an identity or input fingerprint")
	}
	if train.Partition != PartitionTrain || validation.Partition != PartitionValidation {
		t.Fatalf("partition identity mismatch: train=%s validation=%s", train.Partition, validation.Partition)
	}
	if trainInput.Range != split.Partitions[0].UsableRange ||
		validationInput.Range != split.Partitions[1].UsableRange {
		t.Fatal("partition-scoped M13 input did not use the exact leakage-safe usable range")
	}
	if trainInput.Dataset.Fingerprint != plan.DatasetFingerprint ||
		validationInput.Dataset.Fingerprint != plan.DatasetFingerprint {
		t.Fatal("partition execution changed immutable dataset identity")
	}
	if string(trainInput.Strategy.Parameters) != string(validationInput.Strategy.Parameters) {
		t.Fatal("partition execution changed candidate parameters")
	}
	if train.CandleCount != split.Partitions[0].CandleCount ||
		validation.CandleCount != split.Partitions[1].CandleCount {
		t.Fatal("partition execution candle counts do not match split metadata")
	}
}

func TestBuildPartitionExecutionRejectsTestAndUnknownPartitions(t *testing.T) {
	plan := partitionTestPlan(t)
	split := partitionTestSplit(t, plan)
	for _, partition := range []PartitionName{PartitionTest, "unknown"} {
		if _, _, err := BuildPartitionExecution(plan, plan.Trials[0].ID, split, partition); err == nil {
			t.Fatalf("partition %q was accepted for selection execution", partition)
		}
	}
}

func TestBuildPartitionExecutionRejectsForeignTrialAndTamperedSplit(t *testing.T) {
	plan := partitionTestPlan(t)
	split := partitionTestSplit(t, plan)
	if _, _, err := BuildPartitionExecution(plan, "trial_not_in_plan", split, PartitionTrain); err == nil {
		t.Fatal("foreign trial ID was accepted")
	}
	tampered := split
	tampered.Partitions = append([]LeakageSafePartition(nil), split.Partitions...)
	tampered.Partitions[0].UsableRange.End = tampered.Partitions[0].UsableRange.End.Add(time.Hour)
	if _, _, err := BuildPartitionExecution(plan, plan.Trials[0].ID, tampered, PartitionTrain); err == nil {
		t.Fatal("tampered split fingerprint was accepted")
	}
}

func TestBuildPartitionExecutionRejectsDatasetAndRangeMismatch(t *testing.T) {
	plan := partitionTestPlan(t)
	split := partitionTestSplit(t, plan)
	foreign := plan
	foreign.DatasetFingerprint = strings.Repeat("a", 64)
	foreign.BaseInput.Dataset.Fingerprint = foreign.DatasetFingerprint
	if _, _, err := BuildPartitionExecution(foreign, foreign.Trials[0].ID, split, PartitionTrain); err == nil {
		t.Fatal("split for another dataset was accepted")
	}
}
