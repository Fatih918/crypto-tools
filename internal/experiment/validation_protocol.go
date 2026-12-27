package experiment

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"reflect"
	"sort"
	"strings"
	"time"

	"github.com/Fatih918/crypto-tools/internal/backtest"
)

const (
	ValidationProtocolSchemaVersion   = 1
	ValidationProtocolVersion         = "cip-validation-protocol-v1"
	ValidationEvaluationSchemaVersion = 1
)

type ValidationWindowRole string

const (
	ValidationRoleDevelopment           ValidationWindowRole = "development"
	ValidationRoleValidation            ValidationWindowRole = "validation"
	ValidationRoleWalkForwardTrain      ValidationWindowRole = "walk_forward_train"
	ValidationRoleWalkForwardValidation ValidationWindowRole = "walk_forward_validation"
	ValidationRoleWalkForwardTest       ValidationWindowRole = "walk_forward_test"
	ValidationRoleFinalTest             ValidationWindowRole = "final_test"
)

// EvaluationWindow is a named, immutable half-open UTC interval.
type EvaluationWindow struct {
	ID    string                   `json:"id"`
	Range backtest.EvaluationRange `json:"range"`
}

// WalkForwardEvaluationWindow declares one chronological train/validation/test
// cycle. Training ranges may include earlier walk-forward test periods as
// historical data for later cycles; validation and test ranges remain disjoint.
type WalkForwardEvaluationWindow struct {
	ID              string                   `json:"id"`
	TrainingRange   backtest.EvaluationRange `json:"training_range"`
	ValidationRange backtest.EvaluationRange `json:"validation_range"`
	TestRange       backtest.EvaluationRange `json:"test_range"`
}

// ValidationProtocol freezes all assumptions and temporal partitions before
// any evaluation is submitted. It is a domain contract; persistence and
// execution lifecycle are deliberately handled by later M15.1 increments.
type ValidationProtocol struct {
	SchemaVersion        int                                   `json:"schema_version"`
	Version              string                                `json:"version"`
	BaseInput            backtest.BacktestReproducibilityInput `json:"base_input"`
	BaseInputFingerprint string                                `json:"base_input_fingerprint"`
	Development          EvaluationWindow                      `json:"development"`
	Validation           EvaluationWindow                      `json:"validation"`
	WalkForward          []WalkForwardEvaluationWindow         `json:"walk_forward"`
	FinalTest            EvaluationWindow                      `json:"final_test"`
	Fingerprint          string                                `json:"fingerprint"`
}

// BuildValidationProtocol creates a deterministic protocol from a complete
// M13 input and predeclared development, validation, walk-forward, and final
// test windows. It never reads evaluation results.
func BuildValidationProtocol(
	baseInput backtest.BacktestReproducibilityInput,
	development EvaluationWindow,
	validation EvaluationWindow,
	walkForward []WalkForwardEvaluationWindow,
	finalTest EvaluationWindow,
) (ValidationProtocol, error) {
	if err := baseInput.Validate(); err != nil {
		return ValidationProtocol{}, fmt.Errorf("%w: validation protocol base input: %v", ErrInvalidExperiment, err)
	}
	clonedInput, err := cloneBacktestInput(baseInput)
	if err != nil {
		return ValidationProtocol{}, fmt.Errorf("%w: clone validation protocol base input: %v", ErrInvalidExperiment, err)
	}
	baseFingerprint, err := backtest.FingerprintBacktestInput(clonedInput)
	if err != nil {
		return ValidationProtocol{}, fmt.Errorf("%w: fingerprint validation protocol base input: %v", ErrInvalidExperiment, err)
	}
	windows := append([]WalkForwardEvaluationWindow(nil), walkForward...)
	sort.Slice(windows, func(i, j int) bool {
		if windows[i].TestRange.Start.Equal(windows[j].TestRange.Start) {
			return windows[i].ID < windows[j].ID
		}
		return windows[i].TestRange.Start.Before(windows[j].TestRange.Start)
	})
	protocol := ValidationProtocol{
		SchemaVersion:        ValidationProtocolSchemaVersion,
		Version:              ValidationProtocolVersion,
		BaseInput:            clonedInput,
		BaseInputFingerprint: baseFingerprint,
		Development:          development,
		Validation:           validation,
		WalkForward:          windows,
		FinalTest:            finalTest,
	}
	if err := protocol.validateStructure(); err != nil {
		return ValidationProtocol{}, err
	}
	fingerprint, err := protocol.calculateFingerprint()
	if err != nil {
		return ValidationProtocol{}, err
	}
	protocol.Fingerprint = fingerprint
	return protocol, nil
}

// Validate verifies the immutable protocol fingerprint and every temporal
// isolation rule. It does not consult evaluation outcomes.
func (p ValidationProtocol) Validate() error {
	if err := p.validateStructure(); err != nil {
		return err
	}
	fingerprint, err := p.calculateFingerprint()
	if err != nil {
		return err
	}
	if !isValidationSHA256(p.Fingerprint) || fingerprint != p.Fingerprint {
		return fmt.Errorf("%w: validation protocol fingerprint mismatch", ErrInvalidExperiment)
	}
	return nil
}

func (p ValidationProtocol) validateStructure() error {
	if p.SchemaVersion != ValidationProtocolSchemaVersion || p.Version != ValidationProtocolVersion {
		return fmt.Errorf("%w: unsupported validation protocol schema or version", ErrInvalidExperiment)
	}
	if err := p.BaseInput.Validate(); err != nil {
		return fmt.Errorf("%w: base input: %v", ErrInvalidExperiment, err)
	}
	baseFingerprint, err := backtest.FingerprintBacktestInput(p.BaseInput)
	if err != nil || baseFingerprint != p.BaseInputFingerprint {
		return fmt.Errorf("%w: validation protocol base input fingerprint mismatch", ErrInvalidExperiment)
	}
	if err := validateNamedEvaluationWindow(p.Development, "development", p.BaseInput.Range); err != nil {
		return err
	}
	if err := validateNamedEvaluationWindow(p.Validation, "validation", p.BaseInput.Range); err != nil {
		return err
	}
	if err := validateNamedEvaluationWindow(p.FinalTest, "final_test", p.BaseInput.Range); err != nil {
		return err
	}
	if !p.Development.Range.End.Before(p.Validation.Range.Start) &&
		!p.Development.Range.End.Equal(p.Validation.Range.Start) {
		return fmt.Errorf("%w: development and validation windows overlap or are out of order", ErrInvalidExperiment)
	}
	if !p.Validation.Range.End.Before(p.FinalTest.Range.Start) &&
		!p.Validation.Range.End.Equal(p.FinalTest.Range.Start) {
		return fmt.Errorf("%w: validation and final-test windows overlap or are out of order", ErrInvalidExperiment)
	}
	if len(p.WalkForward) == 0 || len(p.WalkForward) > 512 {
		return fmt.Errorf("%w: validation protocol requires 1 to 512 walk-forward windows", ErrInvalidExperiment)
	}

	seenIDs := map[string]struct{}{
		p.Development.ID: {},
		p.Validation.ID:  {},
		p.FinalTest.ID:   {},
	}
	var previousOutOfSampleEnd time.Time
	var walkForwardStart, walkForwardEnd time.Time
	for index, window := range p.WalkForward {
		if strings.TrimSpace(window.ID) == "" || strings.TrimSpace(window.ID) != window.ID {
			return fmt.Errorf("%w: walk-forward window %d requires a canonical ID", ErrInvalidExperiment, index)
		}
		if _, exists := seenIDs[window.ID]; exists {
			return fmt.Errorf("%w: duplicate validation window ID %q", ErrInvalidExperiment, window.ID)
		}
		seenIDs[window.ID] = struct{}{}
		ranges := []struct {
			name  string
			value backtest.EvaluationRange
		}{
			{name: "training", value: window.TrainingRange},
			{name: "validation", value: window.ValidationRange},
			{name: "test", value: window.TestRange},
		}
		for _, item := range ranges {
			if err := item.value.Validate(); err != nil {
				return fmt.Errorf("%w: walk-forward window %q %s range: %v", ErrInvalidExperiment, window.ID, item.name, err)
			}
			if item.value.Start.Before(p.BaseInput.Range.Start) || item.value.End.After(p.BaseInput.Range.End) {
				return fmt.Errorf("%w: walk-forward window %q %s range is outside the immutable source range", ErrInvalidExperiment, window.ID, item.name)
			}
		}
		if window.TrainingRange.End.After(window.ValidationRange.Start) ||
			window.ValidationRange.End.After(window.TestRange.Start) {
			return fmt.Errorf("%w: walk-forward window %q must be ordered training, validation, then test without overlap", ErrInvalidExperiment, window.ID)
		}
		if window.TrainingRange.Start.Before(p.Validation.Range.End) {
			return fmt.Errorf("%w: walk-forward window %q overlaps the reserved validation period", ErrInvalidExperiment, window.ID)
		}
		if index > 0 && window.ValidationRange.Start.Before(previousOutOfSampleEnd) {
			return fmt.Errorf("%w: walk-forward validation/test windows overlap or are not chronological", ErrInvalidExperiment)
		}
		if index == 0 {
			walkForwardStart = window.TrainingRange.Start
		}
		previousOutOfSampleEnd = window.TestRange.End
		walkForwardEnd = window.TestRange.End
	}
	if walkForwardStart.Before(p.Validation.Range.End) {
		return fmt.Errorf("%w: walk-forward schedule overlaps the validation period", ErrInvalidExperiment)
	}
	if walkForwardEnd.After(p.FinalTest.Range.Start) {
		return fmt.Errorf("%w: walk-forward schedule overlaps the untouched final-test period", ErrInvalidExperiment)
	}
	return nil
}

func validateNamedEvaluationWindow(window EvaluationWindow, expectedID string, source backtest.EvaluationRange) error {
	if window.ID != expectedID {
		return fmt.Errorf("%w: %s window ID must be %q", ErrInvalidExperiment, expectedID, expectedID)
	}
	if err := window.Range.Validate(); err != nil {
		return fmt.Errorf("%w: %s window range: %v", ErrInvalidExperiment, expectedID, err)
	}
	if window.Range.Start.Before(source.Start) || window.Range.End.After(source.End) {
		return fmt.Errorf("%w: %s window is outside the immutable source range", ErrInvalidExperiment, expectedID)
	}
	return nil
}

func (p ValidationProtocol) calculateFingerprint() (string, error) {
	payload := struct {
		SchemaVersion        int                           `json:"schema_version"`
		Version              string                        `json:"version"`
		BaseInputFingerprint string                        `json:"base_input_fingerprint"`
		Development          EvaluationWindow              `json:"development"`
		Validation           EvaluationWindow              `json:"validation"`
		WalkForward          []WalkForwardEvaluationWindow `json:"walk_forward"`
		FinalTest            EvaluationWindow              `json:"final_test"`
	}{
		p.SchemaVersion, p.Version, p.BaseInputFingerprint,
		p.Development, p.Validation, p.WalkForward, p.FinalTest,
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return "", fmt.Errorf("%w: encode validation protocol fingerprint: %v", ErrInvalidExperiment, err)
	}
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:]), nil
}

type ValidationEvaluationManifest struct {
	SchemaVersion        int                                   `json:"schema_version"`
	EvaluationID         string                                `json:"evaluation_id"`
	ProtocolFingerprint  string                                `json:"protocol_fingerprint"`
	WindowID             string                                `json:"window_id"`
	Role                 ValidationWindowRole                  `json:"role"`
	Input                backtest.BacktestReproducibilityInput `json:"input"`
	InputFingerprint     string                                `json:"input_fingerprint"`
	ParameterFingerprint string                                `json:"parameter_fingerprint"`
	Fingerprint          string                                `json:"fingerprint"`
}

// BuildValidationEvaluationManifest creates the exact immutable M13 input for
// one declared protocol window. Callers cannot supply a range or assumptions.
func BuildValidationEvaluationManifest(
	protocol ValidationProtocol,
	role ValidationWindowRole,
	windowID string,
) (ValidationEvaluationManifest, error) {
	if err := protocol.Validate(); err != nil {
		return ValidationEvaluationManifest{}, err
	}
	var evaluationRange backtest.EvaluationRange
	switch role {
	case ValidationRoleDevelopment:
		if windowID != protocol.Development.ID {
			return ValidationEvaluationManifest{}, fmt.Errorf("%w: unknown development window", ErrInvalidExperiment)
		}
		evaluationRange = protocol.Development.Range
	case ValidationRoleValidation:
		if windowID != protocol.Validation.ID {
			return ValidationEvaluationManifest{}, fmt.Errorf("%w: unknown validation window", ErrInvalidExperiment)
		}
		evaluationRange = protocol.Validation.Range
	case ValidationRoleFinalTest:
		if windowID != protocol.FinalTest.ID {
			return ValidationEvaluationManifest{}, fmt.Errorf("%w: unknown final-test window", ErrInvalidExperiment)
		}
		evaluationRange = protocol.FinalTest.Range
	case ValidationRoleWalkForwardTrain, ValidationRoleWalkForwardValidation, ValidationRoleWalkForwardTest:
		var selected *WalkForwardEvaluationWindow
		for index := range protocol.WalkForward {
			if protocol.WalkForward[index].ID == windowID {
				selected = &protocol.WalkForward[index]
				break
			}
		}
		if selected == nil {
			return ValidationEvaluationManifest{}, fmt.Errorf("%w: unknown walk-forward window %q", ErrInvalidExperiment, windowID)
		}
		switch role {
		case ValidationRoleWalkForwardTrain:
			evaluationRange = selected.TrainingRange
		case ValidationRoleWalkForwardValidation:
			evaluationRange = selected.ValidationRange
		case ValidationRoleWalkForwardTest:
			evaluationRange = selected.TestRange
		}
	default:
		return ValidationEvaluationManifest{}, fmt.Errorf("%w: unsupported validation evaluation role %q", ErrInvalidExperiment, role)
	}

	input, err := cloneBacktestInput(protocol.BaseInput)
	if err != nil {
		return ValidationEvaluationManifest{}, fmt.Errorf("%w: clone evaluation input: %v", ErrInvalidExperiment, err)
	}
	input.Range = evaluationRange
	inputFingerprint, err := backtest.FingerprintBacktestInput(input)
	if err != nil {
		return ValidationEvaluationManifest{}, fmt.Errorf("%w: fingerprint evaluation input: %v", ErrInvalidExperiment, err)
	}
	parameters, err := canonicalizeJSON(input.Strategy.Parameters)
	if err != nil {
		return ValidationEvaluationManifest{}, fmt.Errorf("%w: canonicalize strategy parameters: %v", ErrInvalidExperiment, err)
	}
	parameterSum := sha256.Sum256(parameters)
	parameterFingerprint := hex.EncodeToString(parameterSum[:])
	manifest := ValidationEvaluationManifest{
		SchemaVersion:        ValidationEvaluationSchemaVersion,
		ProtocolFingerprint:  protocol.Fingerprint,
		WindowID:             windowID,
		Role:                 role,
		Input:                input,
		InputFingerprint:     inputFingerprint,
		ParameterFingerprint: parameterFingerprint,
	}
	manifestFingerprint, err := manifest.calculateFingerprint()
	if err != nil {
		return ValidationEvaluationManifest{}, err
	}
	manifest.Fingerprint = manifestFingerprint
	manifest.EvaluationID = "evaluation_" + manifestFingerprint
	return manifest, nil
}

// Validate recomputes the manifest from the frozen protocol. This proves the
// input assumptions and range were selected by the protocol, not by a caller.
func (m ValidationEvaluationManifest) Validate(protocol ValidationProtocol) error {
	expected, err := BuildValidationEvaluationManifest(protocol, m.Role, m.WindowID)
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(expected, m) {
		return fmt.Errorf("%w: validation evaluation manifest differs from its immutable protocol", ErrInvalidExperiment)
	}
	return nil
}

func (m ValidationEvaluationManifest) calculateFingerprint() (string, error) {
	payload := struct {
		SchemaVersion        int                  `json:"schema_version"`
		ProtocolFingerprint  string               `json:"protocol_fingerprint"`
		WindowID             string               `json:"window_id"`
		Role                 ValidationWindowRole `json:"role"`
		InputFingerprint     string               `json:"input_fingerprint"`
		ParameterFingerprint string               `json:"parameter_fingerprint"`
	}{
		m.SchemaVersion, m.ProtocolFingerprint, m.WindowID, m.Role,
		m.InputFingerprint, m.ParameterFingerprint,
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return "", fmt.Errorf("%w: encode evaluation manifest fingerprint: %v", ErrInvalidExperiment, err)
	}
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:]), nil
}

func isValidationSHA256(value string) bool {
	if len(value) != sha256.Size*2 || strings.TrimSpace(value) != value {
		return false
	}
	decoded, err := hex.DecodeString(value)
	return err == nil && strings.ToLower(value) == value && len(decoded) == sha256.Size
}
