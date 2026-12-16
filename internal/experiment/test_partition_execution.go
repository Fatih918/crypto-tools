package experiment

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"

	"github.com/Fatih918/crypto-tools/internal/backtest"
)

const TestPartitionExecutionSchemaVersion = 1

// TestPartitionExecution is the immutable identity for the single final
// out-of-sample execution authorized by a frozen selection artifact.
type TestPartitionExecution struct {
	SchemaVersion                int                      `json:"schema_version"`
	ID                           string                   `json:"id"`
	SelectionArtifactFingerprint string                   `json:"selection_artifact_fingerprint"`
	SelectedTrialID              string                   `json:"selected_trial_id"`
	PlanFingerprint              string                   `json:"plan_fingerprint"`
	DatasetFingerprint           string                   `json:"dataset_fingerprint"`
	SplitFingerprint             string                   `json:"split_fingerprint"`
	InputFingerprint             string                   `json:"input_fingerprint"`
	Range                        backtest.EvaluationRange `json:"range"`
	CandleCount                  int64                    `json:"candle_count"`
}

// BuildTestPartitionExecution reconstructs the selected trial's exact M13
// input using only the leakage-safe test range. A valid, frozen selection
// artifact is mandatory; arbitrary trial IDs and no-selection artifacts are
// never accepted as execution authority.
func BuildTestPartitionExecution(
	plan Plan,
	artifact SelectionArtifact,
) (TestPartitionExecution, backtest.BacktestReproducibilityInput, error) {
	if err := ValidateSelectionArtifact(artifact, plan); err != nil {
		return TestPartitionExecution{}, backtest.BacktestReproducibilityInput{}, err
	}
	if err := validatePartitionExecutionSplit(plan, artifact.LeakageSafeSplit); err != nil {
		return TestPartitionExecution{}, backtest.BacktestReproducibilityInput{}, err
	}
	selectedTrialID := artifact.Selection.SelectedTrialID
	if selectedTrialID == "" || artifact.Selection.NoSelectionReason != "" {
		return TestPartitionExecution{}, backtest.BacktestReproducibilityInput{},
			fmt.Errorf("%w: frozen selection has no selected candidate", ErrInvalidExperiment)
	}

	var selectedTrial *Trial
	for i := range plan.Trials {
		if plan.Trials[i].ID == selectedTrialID {
			if selectedTrial != nil {
				return TestPartitionExecution{}, backtest.BacktestReproducibilityInput{},
					fmt.Errorf("%w: selected trial ID is duplicated", ErrInvalidExperiment)
			}
			selectedTrial = &plan.Trials[i]
		}
	}
	if selectedTrial == nil {
		return TestPartitionExecution{}, backtest.BacktestReproducibilityInput{},
			fmt.Errorf("%w: selected trial is not part of the immutable plan", ErrInvalidExperiment)
	}

	var selectedCandidate *SelectionCandidateReference
	for i := range artifact.Candidates {
		if artifact.Candidates[i].TrialID == selectedTrialID {
			if selectedCandidate != nil {
				return TestPartitionExecution{}, backtest.BacktestReproducibilityInput{},
					fmt.Errorf("%w: selected candidate reference is duplicated", ErrInvalidExperiment)
			}
			selectedCandidate = &artifact.Candidates[i]
		}
	}
	if selectedCandidate == nil || selectedCandidate.Status != TrialSucceeded ||
		selectedCandidate.ParameterFingerprint != selectedTrial.ParameterFingerprint ||
		selectedCandidate.Train == nil || selectedCandidate.Validation == nil {
		return TestPartitionExecution{}, backtest.BacktestReproducibilityInput{},
			fmt.Errorf("%w: selected candidate lacks exact successful train/validation evidence", ErrInvalidExperiment)
	}

	var selectedDecision *SelectionDecision
	for i := range artifact.Selection.Decisions {
		if artifact.Selection.Decisions[i].TrialID == selectedTrialID {
			if selectedDecision != nil {
				return TestPartitionExecution{}, backtest.BacktestReproducibilityInput{},
					fmt.Errorf("%w: selected decision is duplicated", ErrInvalidExperiment)
			}
			selectedDecision = &artifact.Selection.Decisions[i]
		}
	}
	if selectedDecision == nil || !selectedDecision.Eligible ||
		selectedDecision.ParameterFingerprint != selectedTrial.ParameterFingerprint ||
		selectedDecision.TrainEvidence == "" || selectedDecision.ValidationEvidence == "" {
		return TestPartitionExecution{}, backtest.BacktestReproducibilityInput{},
			fmt.Errorf("%w: selected candidate is not eligible in the frozen decision", ErrInvalidExperiment)
	}

	var testPartition *LeakageSafePartition
	for i := range artifact.LeakageSafeSplit.Partitions {
		if artifact.LeakageSafeSplit.Partitions[i].Name == PartitionTest {
			testPartition = &artifact.LeakageSafeSplit.Partitions[i]
			break
		}
	}
	if testPartition == nil {
		return TestPartitionExecution{}, backtest.BacktestReproducibilityInput{},
			fmt.Errorf("%w: leakage-safe test partition is missing", ErrInvalidExperiment)
	}

	input, err := plan.InputForTrial(selectedTrial.Ordinal)
	if err != nil {
		return TestPartitionExecution{}, backtest.BacktestReproducibilityInput{},
			fmt.Errorf("%w: reconstruct selected trial input: %v", ErrInvalidExperiment, err)
	}
	input.Range = testPartition.UsableRange
	sourceRange := plan.BaseInput.Range
	input.Dataset.SourceRange = &sourceRange
	if err := input.Validate(); err != nil {
		return TestPartitionExecution{}, backtest.BacktestReproducibilityInput{},
			fmt.Errorf("%w: test-scoped M13 input: %v", ErrInvalidExperiment, err)
	}
	inputFingerprint, err := backtest.FingerprintBacktestInput(input)
	if err != nil {
		return TestPartitionExecution{}, backtest.BacktestReproducibilityInput{},
			fmt.Errorf("%w: fingerprint test-scoped M13 input: %v", ErrInvalidExperiment, err)
	}

	identityPayload := struct {
		SchemaVersion                int                      `json:"schema_version"`
		SelectionArtifactFingerprint string                   `json:"selection_artifact_fingerprint"`
		SelectedTrialID              string                   `json:"selected_trial_id"`
		PlanFingerprint              string                   `json:"plan_fingerprint"`
		DatasetFingerprint           string                   `json:"dataset_fingerprint"`
		SplitFingerprint             string                   `json:"split_fingerprint"`
		InputFingerprint             string                   `json:"input_fingerprint"`
		Range                        backtest.EvaluationRange `json:"range"`
		CandleCount                  int64                    `json:"candle_count"`
	}{
		TestPartitionExecutionSchemaVersion, artifact.Fingerprint, selectedTrialID,
		plan.Fingerprint, plan.DatasetFingerprint, artifact.LeakageSafeSplit.Fingerprint,
		inputFingerprint, testPartition.UsableRange, testPartition.CandleCount,
	}
	encoded, err := json.Marshal(identityPayload)
	if err != nil {
		return TestPartitionExecution{}, backtest.BacktestReproducibilityInput{},
			fmt.Errorf("%w: encode test execution identity: %v", ErrInvalidExperiment, err)
	}
	sum := sha256.Sum256(encoded)
	digest := hex.EncodeToString(sum[:])
	execution := TestPartitionExecution{
		SchemaVersion:                TestPartitionExecutionSchemaVersion,
		ID:                           "test_partition_" + digest,
		SelectionArtifactFingerprint: artifact.Fingerprint,
		SelectedTrialID:              selectedTrialID,
		PlanFingerprint:              plan.Fingerprint,
		DatasetFingerprint:           plan.DatasetFingerprint,
		SplitFingerprint:             artifact.LeakageSafeSplit.Fingerprint,
		InputFingerprint:             inputFingerprint,
		Range:                        testPartition.UsableRange,
		CandleCount:                  testPartition.CandleCount,
	}
	return execution, input, nil
}
