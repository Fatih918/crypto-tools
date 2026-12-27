package experiment

import (
	"fmt"

	"github.com/Fatih918/crypto-tools/internal/backtest"
)

// BuildWalkForwardWindowPlan derives the immutable per-window trial plan from
// the parent experiment plan. Trial parameters and resource bounds are retained,
// while every M13 input fingerprint is recomputed for the exact window range.
func BuildWalkForwardWindowPlan(parent Plan, windowRange backtest.EvaluationRange) (Plan, error) {
	if err := validatePlanForSelection(parent); err != nil {
		return Plan{}, fmt.Errorf("%w: parent experiment plan: %v", ErrInvalidExperiment, err)
	}
	if err := windowRange.Validate(); err != nil {
		return Plan{}, fmt.Errorf("%w: window range: %v", ErrInvalidExperiment, err)
	}
	if windowRange.Start.Before(parent.BaseInput.Range.Start) || windowRange.End.After(parent.BaseInput.Range.End) {
		return Plan{}, fmt.Errorf("%w: window range falls outside parent experiment source range", ErrInvalidExperiment)
	}
	windowPlan := parent
	windowPlan.Trials = make([]Trial, len(parent.Trials))
	baseInput, err := cloneBacktestInput(parent.BaseInput)
	if err != nil {
		return Plan{}, fmt.Errorf("%w: clone parent base input: %v", ErrInvalidExperiment, err)
	}
	windowPlan.BaseInput = baseInput
	windowPlan.BaseInput.Range = windowRange
	trialInputs := make([]string, len(parent.Trials))
	for ordinal, parentTrial := range parent.Trials {
		input, err := cloneBacktestInput(windowPlan.BaseInput)
		if err != nil {
			return Plan{}, fmt.Errorf("%w: clone window input: %v", ErrInvalidExperiment, err)
		}
		input.Strategy.Parameters = append(input.Strategy.Parameters[:0], parentTrial.Parameters...)
		if err := input.Validate(); err != nil {
			return Plan{}, fmt.Errorf("%w: validate window trial %d input: %v", ErrInvalidExperiment, ordinal, err)
		}
		fingerprint, err := backtest.FingerprintBacktestInput(input)
		if err != nil {
			return Plan{}, fmt.Errorf("%w: fingerprint window trial %d input: %v", ErrInvalidExperiment, ordinal, err)
		}
		windowPlan.Trials[ordinal] = Trial{
			Ordinal: ordinal, Parameters: append([]byte(nil), parentTrial.Parameters...),
			ParameterFingerprint:     parentTrial.ParameterFingerprint,
			BacktestInputFingerprint: fingerprint,
		}
		trialInputs[ordinal] = fingerprint
	}
	fingerprintPayload := struct {
		SchemaVersion      int                       `json:"schema_version"`
		Strategy           backtest.StrategyIdentity `json:"strategy"`
		ImplementationID   string                    `json:"implementation_id"`
		DatasetFingerprint string                    `json:"dataset_fingerprint"`
		DatasetCandleCount int64                     `json:"dataset_candle_count"`
		Limits             ResourceLimits            `json:"limits"`
		TrialInputs        []string                  `json:"trial_inputs"`
	}{
		SchemaVersion: ExperimentSchemaVersion, Strategy: windowPlan.Strategy,
		ImplementationID: windowPlan.ImplementationID, DatasetFingerprint: windowPlan.DatasetFingerprint,
		DatasetCandleCount: windowPlan.DatasetCandleCount, Limits: windowPlan.Limits, TrialInputs: trialInputs,
	}
	fingerprint, err := hashSelectionValue(fingerprintPayload)
	if err != nil {
		return Plan{}, fmt.Errorf("%w: fingerprint window plan: %v", ErrInvalidExperiment, err)
	}
	windowPlan.Fingerprint = fingerprint
	for ordinal := range windowPlan.Trials {
		windowPlan.Trials[ordinal].ID = trialID(fingerprint, ordinal)
	}
	if err := validatePlanForSelection(windowPlan); err != nil {
		return Plan{}, fmt.Errorf("%w: derived window plan: %v", ErrInvalidExperiment, err)
	}
	return windowPlan, nil
}

func sameWalkForwardRange(left, right backtest.EvaluationRange) bool {
	return left.Start.Equal(right.Start) && left.End.Equal(right.End)
}
