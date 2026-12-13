package experiment

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/Fatih918/crypto-tools/internal/backtest"
	"github.com/Fatih918/crypto-tools/internal/strategy"
)

const (
	ExperimentSchemaVersion         = 1
	DefaultMaxTrials                = 32
	HardMaxTrials                   = 256
	DefaultMaxCandlesPerTrial int64 = 50000
	HardMaxCandlesPerTrial    int64 = 500000
	DefaultMaxTotalCandles    int64 = 250000
	HardMaxTotalCandles       int64 = 2000000
	DefaultMaxParallelWorkers       = 1
	HardMaxParallelWorkers          = 4
)

var (
	ErrInvalidExperiment  = errors.New("invalid experiment definition")
	ErrExperimentTooLarge = errors.New("experiment exceeds configured resource bounds")
)

type ParameterGridDimension struct {
	Name   string            `json:"name"`
	Values []json.RawMessage `json:"values"`
}

type ResourceLimits struct {
	MaxTrials          int   `json:"max_trials"`
	MaxCandlesPerTrial int64 `json:"max_candles_per_trial"`
	MaxTotalCandles    int64 `json:"max_total_candles"`
	MaxParallelWorkers int   `json:"max_parallel_workers"`
}

func DefaultResourceLimits() ResourceLimits {
	return ResourceLimits{
		MaxTrials:          DefaultMaxTrials,
		MaxCandlesPerTrial: DefaultMaxCandlesPerTrial,
		MaxTotalCandles:    DefaultMaxTotalCandles,
		MaxParallelWorkers: DefaultMaxParallelWorkers,
	}
}

func (l ResourceLimits) Validate() error {
	if l.MaxTrials <= 0 || l.MaxTrials > HardMaxTrials {
		return fmt.Errorf("max trials must be between 1 and %d", HardMaxTrials)
	}
	if l.MaxCandlesPerTrial <= 0 || l.MaxCandlesPerTrial > HardMaxCandlesPerTrial {
		return fmt.Errorf("max candles per trial must be between 1 and %d", HardMaxCandlesPerTrial)
	}
	if l.MaxTotalCandles <= 0 || l.MaxTotalCandles > HardMaxTotalCandles {
		return fmt.Errorf("max total candles must be between 1 and %d", HardMaxTotalCandles)
	}
	if l.MaxParallelWorkers <= 0 || l.MaxParallelWorkers > HardMaxParallelWorkers {
		return fmt.Errorf("max parallel workers must be between 1 and %d", HardMaxParallelWorkers)
	}
	return nil
}

type Trial struct {
	Ordinal                  int             `json:"ordinal"`
	ID                       string          `json:"id"`
	Parameters               json.RawMessage `json:"parameters"`
	ParameterFingerprint     string          `json:"parameter_fingerprint"`
	BacktestInputFingerprint string          `json:"backtest_input_fingerprint"`
}

type Plan struct {
	SchemaVersion      int                                   `json:"schema_version"`
	Fingerprint        string                                `json:"fingerprint"`
	Strategy           backtest.StrategyIdentity             `json:"strategy"`
	ImplementationID   string                                `json:"implementation_id"`
	DatasetFingerprint string                                `json:"dataset_fingerprint"`
	DatasetCandleCount int64                                 `json:"dataset_candle_count"`
	BaseInput          backtest.BacktestReproducibilityInput `json:"base_input"`
	TrialCount         int                                   `json:"trial_count"`
	Limits             ResourceLimits                        `json:"limits"`
	Trials             []Trial                               `json:"trials"`
}

// BuildPlan validates and fully enumerates a bounded finite parameter grid.
// It creates no persistence records and executes no backtests.
func BuildPlan(definition strategy.Definition, input backtest.BacktestReproducibilityInput, grid []ParameterGridDimension, datasetCandleCount int64, limits ResourceLimits) (Plan, error) {
	if err := definition.Validate(); err != nil {
		return Plan{}, fmt.Errorf("%w: strategy definition: %v", ErrInvalidExperiment, err)
	}
	if err := limits.Validate(); err != nil {
		return Plan{}, fmt.Errorf("%w: resource limits: %v", ErrInvalidExperiment, err)
	}
	if datasetCandleCount <= 0 {
		return Plan{}, fmt.Errorf("%w: dataset candle count must be positive", ErrInvalidExperiment)
	}
	if datasetCandleCount > limits.MaxCandlesPerTrial {
		return Plan{}, fmt.Errorf("%w: dataset has %d candles; per-trial limit is %d", ErrExperimentTooLarge, datasetCandleCount, limits.MaxCandlesPerTrial)
	}
	if input.Strategy.Identity != definition.Identity {
		return Plan{}, fmt.Errorf("%w: strategy identity does not match definition", ErrInvalidExperiment)
	}
	if input.Strategy.ImplementationID != definition.ImplementationID {
		return Plan{}, fmt.Errorf("%w: implementation ID does not match strategy definition", ErrInvalidExperiment)
	}
	if err := input.Dataset.Validate(); err != nil {
		return Plan{}, fmt.Errorf("%w: dataset: %v", ErrInvalidExperiment, err)
	}
	if err := input.Range.Validate(); err != nil {
		return Plan{}, fmt.Errorf("%w: evaluation range: %v", ErrInvalidExperiment, err)
	}
	if err := input.Validate(); err != nil {
		return Plan{}, fmt.Errorf("%w: backtest inputs: %v", ErrInvalidExperiment, err)
	}
	if input.Dataset.Fingerprint == "" {
		return Plan{}, fmt.Errorf("%w: dataset fingerprint is required", ErrInvalidExperiment)
	}

	dimensions, combinations, err := validateGrid(definition, grid, limits.MaxTrials)
	if err != nil {
		return Plan{}, err
	}
	if datasetCandleCount > int64(^uint64(0)>>1)/int64(combinations) {
		return Plan{}, fmt.Errorf("%w: aggregate candle count overflows", ErrExperimentTooLarge)
	}
	totalCandles := int64(combinations) * datasetCandleCount
	if totalCandles > limits.MaxTotalCandles {
		return Plan{}, fmt.Errorf("%w: experiment requires %d candle evaluations; limit is %d", ErrExperimentTooLarge, totalCandles, limits.MaxTotalCandles)
	}

	baseParameters, err := decodeJSONObject(input.Strategy.Parameters)
	if err != nil {
		return Plan{}, fmt.Errorf("%w: base strategy parameters: %v", ErrInvalidExperiment, err)
	}

	trials := make([]Trial, 0, combinations)
	seenParameterFingerprints := make(map[string]struct{}, combinations)
	current := make(map[string]json.RawMessage, len(baseParameters)+len(dimensions))
	for name, value := range baseParameters {
		current[name] = append(json.RawMessage(nil), value...)
	}
	var enumerate func(int) error
	enumerate = func(index int) error {
		if index == len(dimensions) {
			encoded, err := json.Marshal(current)
			if err != nil {
				return fmt.Errorf("encode trial parameters: %w", err)
			}
			normalized, parameterFingerprint, err := definition.NormalizeParameters(encoded)
			if err != nil {
				return fmt.Errorf("%w: normalize trial parameters: %v", ErrInvalidExperiment, err)
			}
			if _, duplicate := seenParameterFingerprints[parameterFingerprint]; duplicate {
				return fmt.Errorf("%w: parameter grid produces duplicate normalized trial %s", ErrInvalidExperiment, parameterFingerprint)
			}
			seenParameterFingerprints[parameterFingerprint] = struct{}{}

			trialInput := input
			trialInput.Strategy.Parameters = normalized
			inputFingerprint, err := backtest.FingerprintBacktestInput(trialInput)
			if err != nil {
				return fmt.Errorf("%w: fingerprint trial input: %v", ErrInvalidExperiment, err)
			}
			trials = append(trials, Trial{
				Ordinal:                  len(trials),
				Parameters:               append(json.RawMessage(nil), normalized...),
				ParameterFingerprint:     parameterFingerprint,
				BacktestInputFingerprint: inputFingerprint,
			})
			return nil
		}
		dimension := dimensions[index]
		for _, value := range dimension.Values {
			current[dimension.Name] = append(json.RawMessage(nil), value...)
			if err := enumerate(index + 1); err != nil {
				return err
			}
		}
		return nil
	}
	if err := enumerate(0); err != nil {
		return Plan{}, err
	}
	if len(trials) != combinations {
		return Plan{}, fmt.Errorf("%w: internal trial enumeration count mismatch", ErrInvalidExperiment)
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
		SchemaVersion:      ExperimentSchemaVersion,
		Strategy:           definition.Identity,
		ImplementationID:   definition.ImplementationID,
		DatasetFingerprint: input.Dataset.Fingerprint,
		DatasetCandleCount: datasetCandleCount,
		Limits:             limits,
		TrialInputs:        make([]string, len(trials)),
	}
	for i := range trials {
		fingerprintPayload.TrialInputs[i] = trials[i].BacktestInputFingerprint
	}
	payload, err := json.Marshal(fingerprintPayload)
	if err != nil {
		return Plan{}, fmt.Errorf("encode experiment fingerprint input: %w", err)
	}
	sum := sha256.Sum256(payload)
	experimentFingerprint := hex.EncodeToString(sum[:])
	for i := range trials {
		trials[i].ID = trialID(experimentFingerprint, trials[i].Ordinal)
	}

	baseInput, err := cloneBacktestInput(input)
	if err != nil {
		return Plan{}, fmt.Errorf("%w: copy base backtest input: %v", ErrInvalidExperiment, err)
	}

	return Plan{
		SchemaVersion:      ExperimentSchemaVersion,
		Fingerprint:        experimentFingerprint,
		Strategy:           definition.Identity,
		ImplementationID:   definition.ImplementationID,
		DatasetFingerprint: input.Dataset.Fingerprint,
		DatasetCandleCount: datasetCandleCount,
		BaseInput:          baseInput,
		TrialCount:         len(trials),
		Limits:             limits,
		Trials:             trials,
	}, nil
}

func validateGrid(definition strategy.Definition, grid []ParameterGridDimension, maxTrials int) ([]ParameterGridDimension, int, error) {
	if len(grid) == 0 {
		return nil, 0, fmt.Errorf("%w: at least one parameter grid dimension is required", ErrInvalidExperiment)
	}
	known := make(map[string]struct{}, len(definition.Parameters))
	for _, parameter := range definition.Parameters {
		known[parameter.Name] = struct{}{}
	}
	dimensions := make([]ParameterGridDimension, len(grid))
	seen := make(map[string]struct{}, len(grid))
	for i, dimension := range grid {
		if strings.TrimSpace(dimension.Name) == "" {
			return nil, 0, fmt.Errorf("%w: grid parameter name is required", ErrInvalidExperiment)
		}
		if _, ok := known[dimension.Name]; !ok {
			return nil, 0, fmt.Errorf("%w: grid references unknown parameter %q", ErrInvalidExperiment, dimension.Name)
		}
		if _, duplicate := seen[dimension.Name]; duplicate {
			return nil, 0, fmt.Errorf("%w: duplicate grid dimension %q", ErrInvalidExperiment, dimension.Name)
		}
		seen[dimension.Name] = struct{}{}
		if len(dimension.Values) == 0 {
			return nil, 0, fmt.Errorf("%w: grid dimension %q has no values", ErrInvalidExperiment, dimension.Name)
		}
		dimensions[i] = ParameterGridDimension{Name: dimension.Name, Values: make([]json.RawMessage, len(dimension.Values))}
		for j, value := range dimension.Values {
			if len(value) == 0 || !json.Valid(value) {
				return nil, 0, fmt.Errorf("%w: grid value %s[%d] is not valid JSON", ErrInvalidExperiment, dimension.Name, j)
			}
			dimensions[i].Values[j] = append(json.RawMessage(nil), value...)
		}
	}
	sort.Slice(dimensions, func(i, j int) bool { return dimensions[i].Name < dimensions[j].Name })
	count := 1
	for _, dimension := range dimensions {
		if count > maxTrials/len(dimension.Values) {
			return nil, 0, fmt.Errorf("%w: Cartesian product exceeds max trials %d", ErrExperimentTooLarge, maxTrials)
		}
		count *= len(dimension.Values)
	}
	if count > maxTrials {
		return nil, 0, fmt.Errorf("%w: %d trials exceeds max trials %d", ErrExperimentTooLarge, count, maxTrials)
	}
	return dimensions, count, nil
}

func decodeJSONObject(raw json.RawMessage) (map[string]json.RawMessage, error) {
	decoder := json.NewDecoder(strings.NewReader(string(raw)))
	token, err := decoder.Token()
	if err != nil {
		return nil, errors.New("must be a JSON object")
	}
	delimiter, ok := token.(json.Delim)
	if !ok || delimiter != '{' {
		return nil, errors.New("must be a JSON object")
	}
	values := make(map[string]json.RawMessage)
	for decoder.More() {
		token, err := decoder.Token()
		if err != nil {
			return nil, err
		}
		name, ok := token.(string)
		if !ok {
			return nil, errors.New("object key must be a string")
		}
		if _, duplicate := values[name]; duplicate {
			return nil, fmt.Errorf("duplicate JSON key %q", name)
		}
		var value json.RawMessage
		if err := decoder.Decode(&value); err != nil {
			return nil, err
		}
		values[name] = value
	}
	if _, err := decoder.Token(); err != nil {
		return nil, err
	}
	if _, err := decoder.Token(); err == nil {
		return nil, errors.New("multiple JSON values are not allowed")
	}
	return values, nil
}

func trialID(experimentFingerprint string, ordinal int) string {
	sum := sha256.Sum256([]byte(fmt.Sprintf("%s:%d", experimentFingerprint, ordinal)))
	return "trial_" + hex.EncodeToString(sum[:16])
}
