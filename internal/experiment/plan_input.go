package experiment

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"

	"github.com/Fatih918/crypto-tools/internal/backtest"
)

// InputForTrial reconstructs the exact M13 input for one persisted trial.
// It changes only the normalized strategy parameters and verifies the
// resulting fingerprint before returning the input to an execution boundary.
func (p Plan) InputForTrial(ordinal int) (backtest.BacktestReproducibilityInput, error) {
	if p.SchemaVersion != ExperimentSchemaVersion {
		return backtest.BacktestReproducibilityInput{}, fmt.Errorf("%w: persisted plan schema version %d is unsupported", ErrInvalidExperiment, p.SchemaVersion)
	}
	if p.TrialCount <= 0 || p.TrialCount != len(p.Trials) || p.TrialCount > HardMaxTrials {
		return backtest.BacktestReproducibilityInput{}, fmt.Errorf("%w: persisted plan trial count %d does not match %d records", ErrInvalidExperiment, p.TrialCount, len(p.Trials))
	}
	if p.BaseInput.Dataset.Fingerprint != p.DatasetFingerprint {
		return backtest.BacktestReproducibilityInput{}, fmt.Errorf("%w: persisted dataset fingerprint mismatch (base input %q, plan %q)", ErrInvalidExperiment, p.BaseInput.Dataset.Fingerprint, p.DatasetFingerprint)
	}
	if p.BaseInput.Strategy.Identity != p.Strategy {
		return backtest.BacktestReproducibilityInput{}, fmt.Errorf("%w: persisted strategy identity mismatch (base input %+v, plan %+v)", ErrInvalidExperiment, p.BaseInput.Strategy.Identity, p.Strategy)
	}
	if p.BaseInput.Strategy.ImplementationID != p.ImplementationID {
		return backtest.BacktestReproducibilityInput{}, fmt.Errorf("%w: persisted strategy implementation mismatch (base input %q, plan %q)", ErrInvalidExperiment, p.BaseInput.Strategy.ImplementationID, p.ImplementationID)
	}

	var selected *Trial
	for i := range p.Trials {
		if p.Trials[i].Ordinal == ordinal {
			if selected != nil {
				return backtest.BacktestReproducibilityInput{}, fmt.Errorf("%w: duplicate trial ordinal %d", ErrInvalidExperiment, ordinal)
			}
			selected = &p.Trials[i]
		}
	}
	if selected == nil {
		return backtest.BacktestReproducibilityInput{}, fmt.Errorf("%w: trial ordinal %d not found", ErrInvalidExperiment, ordinal)
	}
	if len(selected.Parameters) == 0 || !json.Valid(selected.Parameters) {
		return backtest.BacktestReproducibilityInput{}, fmt.Errorf("%w: trial parameters are invalid", ErrInvalidExperiment)
	}

	input, err := cloneBacktestInput(p.BaseInput)
	if err != nil {
		return backtest.BacktestReproducibilityInput{}, fmt.Errorf("%w: copy trial input: %v", ErrInvalidExperiment, err)
	}
	canonicalParameters, err := canonicalizeJSON(selected.Parameters)
	if err != nil {
		return backtest.BacktestReproducibilityInput{}, fmt.Errorf("%w: canonicalize trial parameters: %v", ErrInvalidExperiment, err)
	}
	input.Strategy.Parameters = canonicalParameters
	if err := input.Validate(); err != nil {
		return backtest.BacktestReproducibilityInput{}, fmt.Errorf("%w: reconstructed trial input: %v", ErrInvalidExperiment, err)
	}
	fingerprint, err := backtest.FingerprintBacktestInput(input)
	if err != nil {
		return backtest.BacktestReproducibilityInput{}, fmt.Errorf("%w: fingerprint reconstructed trial input: %v", ErrInvalidExperiment, err)
	}
	if fingerprint != selected.BacktestInputFingerprint {
		return backtest.BacktestReproducibilityInput{}, fmt.Errorf("%w: reconstructed input fingerprint mismatch for trial %d", ErrInvalidExperiment, ordinal)
	}
	return input, nil
}

func cloneBacktestInput(input backtest.BacktestReproducibilityInput) (backtest.BacktestReproducibilityInput, error) {
	encoded, err := json.Marshal(input)
	if err != nil {
		return backtest.BacktestReproducibilityInput{}, err
	}
	var cloned backtest.BacktestReproducibilityInput
	if err := json.Unmarshal(encoded, &cloned); err != nil {
		return backtest.BacktestReproducibilityInput{}, err
	}
	return cloned, nil
}


// canonicalizeJSON returns stable compact JSON for values persisted through
// PostgreSQL JSONB, which may reorder object keys and add insignificant spaces.
// UseNumber preserves the original numeric representation during normalization.
func canonicalizeJSON(raw json.RawMessage) (json.RawMessage, error) {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return nil, err
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		if err == nil {
			return nil, fmt.Errorf("multiple JSON values are not allowed")
		}
		return nil, err
	}
	encoded, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	return json.RawMessage(encoded), nil
}
