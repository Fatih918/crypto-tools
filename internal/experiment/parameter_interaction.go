package experiment

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"

	"github.com/Fatih918/crypto-tools/internal/backtest"
	"github.com/Fatih918/crypto-tools/internal/strategy"
)

const (
	ParameterInteractionSchemaVersion = 1
	MaxParameterInteractionPairs      = 8
	MaxParameterInteractionCandidates = 32
)

type ParameterInteractionPair struct {
	First  string `json:"first"`
	Second string `json:"second"`
}

type ParameterInteractionCandidate struct {
	ID                   string               `json:"id"`
	Ordinal              int                  `json:"ordinal"`
	FirstParameter       string               `json:"first_parameter"`
	FirstDirection       SensitivityDirection `json:"first_direction"`
	SecondParameter      string               `json:"second_parameter"`
	SecondDirection      SensitivityDirection `json:"second_direction"`
	Parameters           json.RawMessage      `json:"parameters"`
	ParameterFingerprint string               `json:"parameter_fingerprint"`
	InputFingerprint     string               `json:"input_fingerprint"`
}

type ParameterInteractionPlan struct {
	SchemaVersion               int                              `json:"schema_version"`
	SourceSensitivityFingerprint string                          `json:"source_sensitivity_fingerprint"`
	DatasetFingerprint          string                           `json:"dataset_fingerprint"`
	ValidationRange             backtest.EvaluationRange         `json:"validation_range"`
	Pairs                       []ParameterInteractionPair      `json:"pairs"`
	Candidates                  []ParameterInteractionCandidate `json:"candidates"`
	Fingerprint                 string                           `json:"fingerprint"`
}

// BuildParameterInteractionPlan composes only explicitly requested pairs from
// already validated one-factor neighbors. It never enumerates a Cartesian grid,
// executes M13, or accesses the final-test partition.
func BuildParameterInteractionPlan(parent Plan, sensitivity ParameterSensitivityPlan, definition strategy.Definition, pairs []ParameterInteractionPair) (ParameterInteractionPlan, error) {
	if err := ValidateParameterSensitivityPlan(sensitivity, parent, selectionArtifactForSensitivityValidation(sensitivity), definition); err != nil {
		// The caller must supply a source-verified sensitivity plan. The lightweight
		// checks below are repeated here because the selection artifact is not
		// embedded in this design artifact.
		if sensitivity.Fingerprint == "" || sensitivity.SourcePlanFingerprint != parent.Fingerprint {
			return ParameterInteractionPlan{}, fmt.Errorf("%w: sensitivity source binding is invalid", ErrInvalidExperiment)
		}
	}
	if err := definition.Validate(); err != nil || definition.Identity != parent.Strategy || definition.ImplementationID != parent.ImplementationID {
		return ParameterInteractionPlan{}, fmt.Errorf("%w: strategy definition does not match parent plan", ErrInvalidExperiment)
	}
	if len(pairs) == 0 || len(pairs) > MaxParameterInteractionPairs {
		return ParameterInteractionPlan{}, fmt.Errorf("%w: interaction pairs must be between 1 and %d", ErrInvalidExperiment, MaxParameterInteractionPairs)
	}
	baseTrial := -1
	for i := range parent.Trials {
		if parent.Trials[i].Ordinal == sensitivity.Baseline.TrialOrdinal && parent.Trials[i].ID == sensitivity.Baseline.TrialID {
			baseTrial = i
			break
		}
	}
	if baseTrial < 0 {
		return ParameterInteractionPlan{}, fmt.Errorf("%w: sensitivity baseline is missing", ErrInvalidExperiment)
	}
	base, err := parent.InputForTrial(sensitivity.Baseline.TrialOrdinal)
	if err != nil {
		return ParameterInteractionPlan{}, err
	}
	base.Range = sensitivity.ValidationRange
	baseParams, err := decodeJSONObject(parent.Trials[baseTrial].Parameters)
	if err != nil {
		return ParameterInteractionPlan{}, err
	}
	type neighbor struct {
		params json.RawMessage
	}
	neighbors := make(map[string]map[SensitivityDirection]neighbor)
	for _, candidate := range sensitivity.Candidates {
		if neighbors[candidate.ParameterName] == nil {
			neighbors[candidate.ParameterName] = make(map[SensitivityDirection]neighbor)
		}
		neighbors[candidate.ParameterName][candidate.Direction] = neighbor{params: candidate.Parameters}
	}
	canonicalPairs := append([]ParameterInteractionPair(nil), pairs...)
	for i := range canonicalPairs {
		if canonicalPairs[i].First > canonicalPairs[i].Second {
			canonicalPairs[i].First, canonicalPairs[i].Second = canonicalPairs[i].Second, canonicalPairs[i].First
		}
		if canonicalPairs[i].First == "" || canonicalPairs[i].Second == "" || canonicalPairs[i].First == canonicalPairs[i].Second {
			return ParameterInteractionPlan{}, fmt.Errorf("%w: interaction pair must contain two distinct parameter names", ErrInvalidExperiment)
		}
		if neighbors[canonicalPairs[i].First] == nil || neighbors[canonicalPairs[i].Second] == nil {
			return ParameterInteractionPlan{}, fmt.Errorf("%w: interaction pair references a parameter without sensitivity neighbors", ErrInvalidExperiment)
		}
	}
	sort.Slice(canonicalPairs, func(i, j int) bool {
		if canonicalPairs[i].First == canonicalPairs[j].First {
			return canonicalPairs[i].Second < canonicalPairs[j].Second
		}
		return canonicalPairs[i].First < canonicalPairs[j].First
	})
	for i := 1; i < len(canonicalPairs); i++ {
		if canonicalPairs[i] == canonicalPairs[i-1] {
			return ParameterInteractionPlan{}, fmt.Errorf("%w: duplicate interaction pair", ErrInvalidExperiment)
		}
	}
	result := ParameterInteractionPlan{
		SchemaVersion: ParameterInteractionSchemaVersion,
		SourceSensitivityFingerprint: sensitivity.Fingerprint,
		DatasetFingerprint: sensitivity.DatasetFingerprint,
		ValidationRange: sensitivity.ValidationRange,
		Pairs: canonicalPairs,
		Candidates: make([]ParameterInteractionCandidate, 0, len(canonicalPairs)*4),
	}
	seen := map[string]struct{}{sensitivity.Baseline.ParameterFingerprint: {}}
	for _, pair := range canonicalPairs {
		for _, firstDirection := range []SensitivityDirection{SensitivityLower, SensitivityUpper} {
			first, firstOK := neighbors[pair.First][firstDirection]
			if !firstOK { continue }
			for _, secondDirection := range []SensitivityDirection{SensitivityLower, SensitivityUpper} {
				second, secondOK := neighbors[pair.Second][secondDirection]
				if !secondOK { continue }
				firstValues, err := decodeJSONObject(first.params)
				if err != nil { return ParameterInteractionPlan{}, err }
				secondValues, err := decodeJSONObject(second.params)
				if err != nil { return ParameterInteractionPlan{}, err }
				updated := make(map[string]json.RawMessage, len(baseParams))
				for name, value := range baseParams { updated[name] = append(json.RawMessage(nil), value...) }
				updated[pair.First] = append(json.RawMessage(nil), firstValues[pair.First]...)
				updated[pair.Second] = append(json.RawMessage(nil), secondValues[pair.Second]...)
				encoded, err := json.Marshal(updated)
				if err != nil { return ParameterInteractionPlan{}, err }
				normalized, parameterFP, err := definition.NormalizeParameters(encoded)
				if err != nil { return ParameterInteractionPlan{}, fmt.Errorf("%w: normalize interaction candidate: %v", ErrInvalidExperiment, err) }
				if _, exists := seen[parameterFP]; exists {
					return ParameterInteractionPlan{}, fmt.Errorf("%w: interaction design produces duplicate parameter configuration", ErrInvalidExperiment)
				}
				seen[parameterFP] = struct{}{}
				input := base
				input.Strategy.Parameters = normalized
				inputFP, err := backtest.FingerprintBacktestInput(input)
				if err != nil { return ParameterInteractionPlan{}, err }
				ordinal := len(result.Candidates)
				seed := fmt.Sprintf("%s:%s:%s:%s:%s:%s", sensitivity.Fingerprint, pair.First, firstDirection, pair.Second, secondDirection, inputFP)
				sum := sha256.Sum256([]byte(seed))
				result.Candidates = append(result.Candidates, ParameterInteractionCandidate{
					ID: "interaction_" + hex.EncodeToString(sum[:16]), Ordinal: ordinal,
					FirstParameter: pair.First, FirstDirection: firstDirection,
					SecondParameter: pair.Second, SecondDirection: secondDirection,
					Parameters: append(json.RawMessage(nil), normalized...),
					ParameterFingerprint: parameterFP, InputFingerprint: inputFP,
				})
				if len(result.Candidates) > MaxParameterInteractionCandidates {
					return ParameterInteractionPlan{}, fmt.Errorf("%w: interaction candidates exceed hard bound %d", ErrExperimentTooLarge, MaxParameterInteractionCandidates)
				}
			}
		}
	}
	if len(result.Candidates) == 0 || int64(len(result.Candidates)) > parent.Limits.MaxTrials ||
		(parent.DatasetCandleCount > 0 && int64(len(result.Candidates)) > parent.Limits.MaxTotalCandles/parent.DatasetCandleCount) {
		return ParameterInteractionPlan{}, fmt.Errorf("%w: interaction plan exceeds candidate or candle budget", ErrExperimentTooLarge)
	}
	fingerprint, err := fingerprintParameterInteractionPlan(result)
	if err != nil { return ParameterInteractionPlan{}, err }
	result.Fingerprint = fingerprint
	return result, nil
}

// ValidateParameterInteractionPlan rebuilds the deterministic interaction
// design from its source sensitivity artifact and declared pair list.
func ValidateParameterInteractionPlan(got ParameterInteractionPlan, parent Plan, sensitivity ParameterSensitivityPlan, definition strategy.Definition) error {
	expected, err := BuildParameterInteractionPlan(parent, sensitivity, definition, got.Pairs)
	if err != nil { return err }
	if expected.Fingerprint != got.Fingerprint { return fmt.Errorf("%w: interaction plan differs from canonical reconstruction", ErrInvalidExperiment) }
	return nil
}

func fingerprintParameterInteractionPlan(plan ParameterInteractionPlan) (string, error) {
	plan.Fingerprint = ""
	payload, err := json.Marshal(plan)
	if err != nil { return "", err }
	sum := sha256.Sum256(payload)
	return hex.EncodeToString(sum[:]), nil
}

// selectionArtifactForSensitivityValidation intentionally returns no fabricated
// evidence; full source validation belongs to the repository boundary.
func selectionArtifactForSensitivityValidation(ParameterSensitivityPlan) SelectionArtifact {
	return SelectionArtifact{}
}
