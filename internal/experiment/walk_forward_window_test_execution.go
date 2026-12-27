package experiment

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"reflect"

	"github.com/Fatih918/crypto-tools/internal/backtest"
)

const WalkForwardWindowTestExecutionSchemaVersion = 1

// WalkForwardWindowTestExecution is the immutable authority to execute the
// untouched test partition of exactly one persisted schedule window.
type WalkForwardWindowTestExecution struct {
	SchemaVersion               int                      `json:"schema_version"`
	ID                          string                   `json:"id"`
	ExperimentID                string                   `json:"experiment_id"`
	ScheduleFingerprint         string                   `json:"schedule_fingerprint"`
	WindowID                    string                   `json:"window_id"`
	WindowIndex                 int                      `json:"window_index"`
	WindowRange                 backtest.EvaluationRange `json:"window_range"`
	SelectionFingerprint        string                   `json:"selection_fingerprint"`
	SelectedTrialID             string                   `json:"selected_trial_id"`
	PlanFingerprint             string                   `json:"plan_fingerprint"`
	DatasetFingerprint          string                   `json:"dataset_fingerprint"`
	StrategyFingerprint         string                   `json:"strategy_fingerprint"`
	EngineVersion               string                   `json:"engine_version"`
	MetricVersion               string                   `json:"metric_version"`
	ExecutionCostFingerprint    string                   `json:"execution_cost_fingerprint"`
	SplitFingerprint            string                   `json:"split_fingerprint"`
	LeakageSafeSplitFingerprint string                   `json:"leakage_safe_split_fingerprint"`
	InputFingerprint            string                   `json:"input_fingerprint"`
	TestRange                   backtest.EvaluationRange `json:"test_range"`
	CandleCount                 int64                    `json:"candle_count"`
	Fingerprint                 string                   `json:"fingerprint"`
}

// BuildWalkForwardWindowTestExecution derives an execution identity from the
// canonical schedule, exact window selection, and immutable experiment plan.
// It never accepts a caller-supplied M13 input or arbitrary trial identifier.
func BuildWalkForwardWindowTestExecution(
	experimentID string,
	schedule WalkForwardSchedule,
	windowID string,
	plan Plan,
	selection WalkForwardWindowSelection,
) (WalkForwardWindowTestExecution, backtest.BacktestReproducibilityInput, error) {
	if experimentID == "" {
		return WalkForwardWindowTestExecution{}, backtest.BacktestReproducibilityInput{}, fmt.Errorf("%w: experiment ID is required", ErrInvalidExperiment)
	}
	if err := ValidateWalkForwardSchedule(schedule); err != nil {
		return WalkForwardWindowTestExecution{}, backtest.BacktestReproducibilityInput{}, fmt.Errorf("%w: canonical schedule: %v", ErrInvalidExperiment, err)
	}
	window, err := findCanonicalWalkForwardWindow(schedule, windowID)
	if err != nil {
		return WalkForwardWindowTestExecution{}, backtest.BacktestReproducibilityInput{}, err
	}
	if selection.WindowID != window.ID || selection.ScheduleFingerprint != schedule.Fingerprint {
		return WalkForwardWindowTestExecution{}, backtest.BacktestReproducibilityInput{}, fmt.Errorf("%w: selection is not bound to the requested schedule window", ErrInvalidExperiment)
	}
	if err := ValidatePersistedWalkForwardWindowSelection(selection, schedule, plan); err != nil {
		return WalkForwardWindowTestExecution{}, backtest.BacktestReproducibilityInput{}, fmt.Errorf("%w: integrity-validated window selection required: %v", ErrInvalidExperiment, err)
	}
	windowPlan, err := BuildWalkForwardWindowPlan(plan, window.Range)
	if err != nil {
		return WalkForwardWindowTestExecution{}, backtest.BacktestReproducibilityInput{}, fmt.Errorf("%w: derive immutable window plan: %v", ErrInvalidExperiment, err)
	}
	selected, input, err := BuildTestPartitionExecution(windowPlan, selection.SelectionArtifact)
	if err != nil {
		return WalkForwardWindowTestExecution{}, backtest.BacktestReproducibilityInput{}, fmt.Errorf("%w: selected window candidate is not executable: %v", ErrInvalidExperiment, err)
	}
	if selected.SplitFingerprint != window.LeakageSafeSplit.Fingerprint ||
		selected.Range != window.LeakageSafeSplit.Partitions[2].UsableRange ||
		selected.CandleCount != window.LeakageSafeSplit.Partitions[2].CandleCount {
		return WalkForwardWindowTestExecution{}, backtest.BacktestReproducibilityInput{}, fmt.Errorf("%w: reconstructed test input differs from canonical window test partition", ErrInvalidExperiment)
	}
	parentSelectedTrialID := ""
	for ordinal, windowTrial := range windowPlan.Trials {
		if windowTrial.ID == selection.Selection.SelectedTrialID {
			if ordinal >= len(plan.Trials) {
				return WalkForwardWindowTestExecution{}, backtest.BacktestReproducibilityInput{}, fmt.Errorf("%w: selected window trial ordinal is outside parent plan", ErrInvalidExperiment)
			}
			parentSelectedTrialID = plan.Trials[ordinal].ID
			break
		}
	}
	if parentSelectedTrialID == "" {
		return WalkForwardWindowTestExecution{}, backtest.BacktestReproducibilityInput{}, fmt.Errorf("%w: selected window trial cannot be mapped to parent experiment trial", ErrInvalidExperiment)
	}

	execution := WalkForwardWindowTestExecution{
		SchemaVersion:               WalkForwardWindowTestExecutionSchemaVersion,
		ExperimentID:                experimentID,
		ScheduleFingerprint:         schedule.Fingerprint,
		WindowID:                    window.ID,
		WindowIndex:                 window.Index,
		WindowRange:                 window.Range,
		SelectionFingerprint:        selection.Fingerprint,
		SelectedTrialID:             parentSelectedTrialID,
		PlanFingerprint:             plan.Fingerprint,
		DatasetFingerprint:          schedule.Identity.DatasetFingerprint,
		StrategyFingerprint:         schedule.Identity.StrategyFingerprint,
		EngineVersion:               schedule.Identity.EngineVersion,
		MetricVersion:               schedule.Identity.MetricVersion,
		ExecutionCostFingerprint:    schedule.Identity.ExecutionCostFingerprint,
		SplitFingerprint:            window.Split.Fingerprint,
		LeakageSafeSplitFingerprint: window.LeakageSafeSplit.Fingerprint,
		InputFingerprint:            selected.InputFingerprint,
		TestRange:                   selected.Range,
		CandleCount:                 selected.CandleCount,
	}
	fingerprint, err := fingerprintWalkForwardWindowTestExecution(execution)
	if err != nil {
		return WalkForwardWindowTestExecution{}, backtest.BacktestReproducibilityInput{}, fmt.Errorf("%w: fingerprint window execution: %v", ErrInvalidExperiment, err)
	}
	execution.Fingerprint = fingerprint
	execution.ID = "walk_forward_test_" + fingerprint
	return execution, input, nil
}

// ValidateWalkForwardWindowTestExecution rebuilds the complete identity and
// input from immutable persisted authorities; normalized fields are not trusted.
func ValidateWalkForwardWindowTestExecution(
	execution WalkForwardWindowTestExecution,
	schedule WalkForwardSchedule,
	plan Plan,
	selection WalkForwardWindowSelection,
) error {
	if execution.SchemaVersion != WalkForwardWindowTestExecutionSchemaVersion {
		return fmt.Errorf("%w: unsupported walk-forward test execution schema version %d", ErrInvalidExperiment, execution.SchemaVersion)
	}
	expected, _, err := BuildWalkForwardWindowTestExecution(
		execution.ExperimentID, schedule, execution.WindowID, plan, selection,
	)
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(expected, execution) {
		return fmt.Errorf("%w: persisted walk-forward test execution differs from canonical reconstruction", ErrInvalidExperiment)
	}
	return nil
}

func fingerprintWalkForwardWindowTestExecution(execution WalkForwardWindowTestExecution) (string, error) {
	payload := struct {
		SchemaVersion               int                      `json:"schema_version"`
		ExperimentID                string                   `json:"experiment_id"`
		ScheduleFingerprint         string                   `json:"schedule_fingerprint"`
		WindowID                    string                   `json:"window_id"`
		WindowIndex                 int                      `json:"window_index"`
		WindowRange                 backtest.EvaluationRange `json:"window_range"`
		SelectionFingerprint        string                   `json:"selection_fingerprint"`
		SelectedTrialID             string                   `json:"selected_trial_id"`
		PlanFingerprint             string                   `json:"plan_fingerprint"`
		DatasetFingerprint          string                   `json:"dataset_fingerprint"`
		StrategyFingerprint         string                   `json:"strategy_fingerprint"`
		EngineVersion               string                   `json:"engine_version"`
		MetricVersion               string                   `json:"metric_version"`
		ExecutionCostFingerprint    string                   `json:"execution_cost_fingerprint"`
		SplitFingerprint            string                   `json:"split_fingerprint"`
		LeakageSafeSplitFingerprint string                   `json:"leakage_safe_split_fingerprint"`
		InputFingerprint            string                   `json:"input_fingerprint"`
		TestRange                   backtest.EvaluationRange `json:"test_range"`
		CandleCount                 int64                    `json:"candle_count"`
	}{
		execution.SchemaVersion, execution.ExperimentID, execution.ScheduleFingerprint,
		execution.WindowID, execution.WindowIndex, execution.WindowRange,
		execution.SelectionFingerprint, execution.SelectedTrialID, execution.PlanFingerprint,
		execution.DatasetFingerprint, execution.StrategyFingerprint, execution.EngineVersion,
		execution.MetricVersion, execution.ExecutionCostFingerprint, execution.SplitFingerprint,
		execution.LeakageSafeSplitFingerprint, execution.InputFingerprint, execution.TestRange,
		execution.CandleCount,
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:]), nil
}
