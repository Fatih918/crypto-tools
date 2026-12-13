package strategy

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"regexp"
	"strconv"
	"strings"

	backtest "github.com/Fatih918/crypto-tools/internal/backtest"
)

type ParameterType string

const (
	ParameterInteger ParameterType = "integer"
	ParameterNumber  ParameterType = "number"
	ParameterBoolean ParameterType = "boolean"
	ParameterString  ParameterType = "string"
	ParameterEnum    ParameterType = "enum"
)

type ParameterDefinition struct {
	Name       string          `json:"name"`
	Type       ParameterType   `json:"type"`
	Required   bool            `json:"required"`
	Default    json.RawMessage `json:"default,omitempty"`
	Minimum    *float64        `json:"minimum,omitempty"`
	Maximum    *float64        `json:"maximum,omitempty"`
	EnumValues []string        `json:"enum_values,omitempty"`
}

type DataRequirement struct {
	ID          string `json:"id"`
	Description string `json:"description"`
	Finality    string `json:"finality"`
	Quality     string `json:"quality"`
}

// Definition is the immutable, reviewable specification for one strategy version.
// A definition describes semantics; it does not implement or emit trading signals.
type Definition struct {
	Identity              backtest.StrategyIdentity `json:"identity"`
	Name                  string                    `json:"name"`
	Hypothesis            string                    `json:"hypothesis"`
	MarketTypes           []string                  `json:"market_types"`
	Directions            []string                  `json:"directions"`
	Timeframes            []string                  `json:"timeframes"`
	Parameters            []ParameterDefinition     `json:"parameters"`
	RequiredData          []DataRequirement         `json:"required_data"`
	SignalAvailability    string                    `json:"signal_availability"`
	EntrySemantics        string                    `json:"entry_semantics"`
	StopSemantics         string                    `json:"stop_semantics"`
	InvalidationSemantics string                    `json:"invalidation_semantics"`
	ExitSemantics         string                    `json:"exit_semantics"`
	UnsupportedBehavior   string                    `json:"unsupported_behavior"`
	ImplementationID      string                    `json:"implementation_id"`
}

var (
	parameterNamePattern = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`)
	timeframePattern     = regexp.MustCompile(`^[1-9][0-9]*(m|h|d|w)$`)
)

func (d Definition) Validate() error {
	if err := d.Identity.Validate(); err != nil {
		return fmt.Errorf("strategy identity: %w", err)
	}
	for name, value := range map[string]string{
		"name": d.Name, "hypothesis": d.Hypothesis,
		"signal availability": d.SignalAvailability, "entry semantics": d.EntrySemantics,
		"stop semantics": d.StopSemantics, "invalidation semantics": d.InvalidationSemantics,
		"exit semantics": d.ExitSemantics, "unsupported behavior": d.UnsupportedBehavior,
		"implementation ID": d.ImplementationID,
	} {
		if strings.TrimSpace(value) == "" {
			return fmt.Errorf("strategy %s is required", name)
		}
	}
	if err := validateUniqueValues("market types", d.MarketTypes); err != nil {
		return err
	}
	if err := validateUniqueValues("directions", d.Directions); err != nil {
		return err
	}
	for _, direction := range d.Directions {
		if direction != "long" && direction != "short" {
			return fmt.Errorf("unsupported strategy direction %q", direction)
		}
	}
	if err := validateUniqueValues("timeframes", d.Timeframes); err != nil {
		return err
	}
	for _, timeframe := range d.Timeframes {
		if !timeframePattern.MatchString(timeframe) {
			return fmt.Errorf("invalid supported timeframe %q", timeframe)
		}
	}
	if len(d.Parameters) == 0 {
		return errors.New("at least one parameter definition is required")
	}
	seenParameters := make(map[string]struct{}, len(d.Parameters))
	for _, parameter := range d.Parameters {
		if !parameterNamePattern.MatchString(parameter.Name) {
			return fmt.Errorf("invalid parameter name %q", parameter.Name)
		}
		if _, exists := seenParameters[parameter.Name]; exists {
			return fmt.Errorf("duplicate parameter %q", parameter.Name)
		}
		seenParameters[parameter.Name] = struct{}{}
		if err := validateParameterDefinition(parameter); err != nil {
			return fmt.Errorf("parameter %q: %w", parameter.Name, err)
		}
	}
	if len(d.RequiredData) == 0 {
		return errors.New("at least one data requirement is required")
	}
	seenData := make(map[string]struct{}, len(d.RequiredData))
	for _, requirement := range d.RequiredData {
		if strings.TrimSpace(requirement.ID) == "" || strings.TrimSpace(requirement.Description) == "" ||
			strings.TrimSpace(requirement.Finality) == "" || strings.TrimSpace(requirement.Quality) == "" {
			return errors.New("data requirement ID, description, finality, and quality are required")
		}
		if _, exists := seenData[requirement.ID]; exists {
			return fmt.Errorf("duplicate data requirement %q", requirement.ID)
		}
		seenData[requirement.ID] = struct{}{}
	}
	return nil
}

func validateUniqueValues(label string, values []string) error {
	if len(values) == 0 {
		return fmt.Errorf("at least one supported %s value is required", label)
	}
	seen := make(map[string]struct{}, len(values))
	for _, value := range values {
		if strings.TrimSpace(value) == "" {
			return fmt.Errorf("%s values must not be blank", label)
		}
		if _, exists := seen[value]; exists {
			return fmt.Errorf("duplicate %s value %q", label, value)
		}
		seen[value] = struct{}{}
	}
	return nil
}

func validateParameterDefinition(parameter ParameterDefinition) error {
	switch parameter.Type {
	case ParameterInteger, ParameterNumber:
	case ParameterBoolean, ParameterString:
		if parameter.Minimum != nil || parameter.Maximum != nil {
			return errors.New("minimum and maximum are only valid for numeric parameters")
		}
	case ParameterEnum:
		if parameter.Minimum != nil || parameter.Maximum != nil {
			return errors.New("minimum and maximum are only valid for numeric parameters")
		}
		if err := validateUniqueValues("enum", parameter.EnumValues); err != nil {
			return err
		}
	default:
		return fmt.Errorf("unsupported parameter type %q", parameter.Type)
	}
	if parameter.Minimum != nil && (math.IsNaN(*parameter.Minimum) || math.IsInf(*parameter.Minimum, 0)) {
		return errors.New("minimum must be finite")
	}
	if parameter.Maximum != nil && (math.IsNaN(*parameter.Maximum) || math.IsInf(*parameter.Maximum, 0)) {
		return errors.New("maximum must be finite")
	}
	if parameter.Minimum != nil && parameter.Maximum != nil && *parameter.Minimum > *parameter.Maximum {
		return errors.New("minimum must not exceed maximum")
	}
	if len(parameter.Default) > 0 {
		if _, err := normalizeParameterValue(parameter, parameter.Default); err != nil {
			return fmt.Errorf("invalid default: %w", err)
		}
	}
	return nil
}

// NormalizeParameters applies defaults, rejects unknown/duplicate keys, validates
// types and bounds, and returns stable JSON plus its SHA-256 fingerprint.
func (d Definition) NormalizeParameters(input json.RawMessage) (json.RawMessage, string, error) {
	if err := d.Validate(); err != nil {
		return nil, "", fmt.Errorf("strategy definition: %w", err)
	}
	values, err := decodeObjectStrict(input)
	if err != nil {
		return nil, "", fmt.Errorf("strategy parameters: %w", err)
	}
	known := make(map[string]ParameterDefinition, len(d.Parameters))
	for _, parameter := range d.Parameters {
		known[parameter.Name] = parameter
	}
	for name := range values {
		if _, exists := known[name]; !exists {
			return nil, "", fmt.Errorf("unknown strategy parameter %q", name)
		}
	}
	normalized := make(map[string]any, len(d.Parameters))
	for _, parameter := range d.Parameters {
		raw, exists := values[parameter.Name]
		if !exists {
			if len(parameter.Default) > 0 {
				raw = parameter.Default
			} else if parameter.Required {
				return nil, "", fmt.Errorf("required strategy parameter %q is missing", parameter.Name)
			} else {
				continue
			}
		}
		value, err := normalizeParameterValue(parameter, raw)
		if err != nil {
			return nil, "", fmt.Errorf("strategy parameter %q: %w", parameter.Name, err)
		}
		normalized[parameter.Name] = value
	}
	encoded, err := json.Marshal(normalized)
	if err != nil {
		return nil, "", fmt.Errorf("encode canonical strategy parameters: %w", err)
	}
	sum := sha256.Sum256(encoded)
	return encoded, hex.EncodeToString(sum[:]), nil
}

func decodeObjectStrict(input json.RawMessage) (map[string]json.RawMessage, error) {
	decoder := json.NewDecoder(bytes.NewReader(input))
	token, err := decoder.Token()
	if err != nil {
		return nil, errors.New("must be a JSON object")
	}
	if delimiter, ok := token.(json.Delim); !ok || delimiter != '{' {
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
			return nil, fmt.Errorf("duplicate parameter key %q", name)
		}
		var raw json.RawMessage
		if err := decoder.Decode(&raw); err != nil {
			return nil, err
		}
		values[name] = raw
	}
	if _, err := decoder.Token(); err != nil {
		return nil, err
	}
	if _, err := decoder.Token(); err != io.EOF {
		if err == nil {
			return nil, errors.New("multiple JSON values are not allowed")
		}
		return nil, err
	}
	return values, nil
}

func normalizeParameterValue(parameter ParameterDefinition, raw json.RawMessage) (any, error) {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return nil, errors.New("must be valid JSON")
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return nil, errors.New("must contain exactly one JSON value")
	}
	switch parameter.Type {
	case ParameterInteger:
		number, ok := value.(json.Number)
		if !ok {
			return nil, errors.New("must be an integer")
		}
		integer, err := strconv.ParseInt(number.String(), 10, 64)
		if err != nil {
			return nil, errors.New("must be a 64-bit integer")
		}
		if err := validateNumericBounds(parameter, float64(integer)); err != nil {
			return nil, err
		}
		return integer, nil
	case ParameterNumber:
		number, ok := value.(json.Number)
		if !ok {
			return nil, errors.New("must be a number")
		}
		parsed, err := strconv.ParseFloat(number.String(), 64)
		if err != nil || math.IsNaN(parsed) || math.IsInf(parsed, 0) {
			return nil, errors.New("must be a finite number")
		}
		if err := validateNumericBounds(parameter, parsed); err != nil {
			return nil, err
		}
		return parsed, nil
	case ParameterBoolean:
		boolean, ok := value.(bool)
		if !ok {
			return nil, errors.New("must be a boolean")
		}
		return boolean, nil
	case ParameterString, ParameterEnum:
		stringValue, ok := value.(string)
		if !ok {
			return nil, errors.New("must be a string")
		}
		if parameter.Type == ParameterEnum {
			for _, allowed := range parameter.EnumValues {
				if stringValue == allowed {
					return stringValue, nil
				}
			}
			return nil, fmt.Errorf("must be one of %v", parameter.EnumValues)
		}
		return stringValue, nil
	default:
		return nil, fmt.Errorf("unsupported parameter type %q", parameter.Type)
	}
}

func validateNumericBounds(parameter ParameterDefinition, value float64) error {
	if parameter.Minimum != nil && value < *parameter.Minimum {
		return fmt.Errorf("must be greater than or equal to %v", *parameter.Minimum)
	}
	if parameter.Maximum != nil && value > *parameter.Maximum {
		return fmt.Errorf("must be less than or equal to %v", *parameter.Maximum)
	}
	return nil
}

func cloneDefinition(definition Definition) Definition {
	clone := definition
	clone.MarketTypes = append([]string(nil), definition.MarketTypes...)
	clone.Directions = append([]string(nil), definition.Directions...)
	clone.Timeframes = append([]string(nil), definition.Timeframes...)
	clone.Parameters = make([]ParameterDefinition, len(definition.Parameters))
	for i, parameter := range definition.Parameters {
		clone.Parameters[i] = parameter
		clone.Parameters[i].Default = append(json.RawMessage(nil), parameter.Default...)
		clone.Parameters[i].EnumValues = append([]string(nil), parameter.EnumValues...)
		if parameter.Minimum != nil {
			value := *parameter.Minimum
			clone.Parameters[i].Minimum = &value
		}
		if parameter.Maximum != nil {
			value := *parameter.Maximum
			clone.Parameters[i].Maximum = &value
		}
	}
	clone.RequiredData = append([]DataRequirement(nil), definition.RequiredData...)
	return clone
}
