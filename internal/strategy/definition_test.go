package strategy

import (
	"encoding/json"
	"strings"
	"testing"

	backtest "github.com/Fatih918/crypto-tools/internal/backtest"
)

func testDefinition() Definition {
	minimum, maximum := 2.0, 100.0
	return Definition{
		Identity:    backtest.StrategyIdentity{ID: "pattern.pullback", Version: 1},
		Name:        "Pattern Pullback",
		Hypothesis:  "A confirmed pullback may continue in the prevailing direction.",
		MarketTypes: []string{"spot"},
		Directions:  []string{"long"},
		Timeframes:  []string{"1h", "4h"},
		Parameters: []ParameterDefinition{
			{Name: "lookback", Type: ParameterInteger, Required: true, Default: json.RawMessage("20"), Minimum: &minimum, Maximum: &maximum},
			{Name: "threshold", Type: ParameterNumber, Required: true, Default: json.RawMessage("1.5")},
			{Name: "enabled", Type: ParameterBoolean, Default: json.RawMessage("true")},
			{Name: "mode", Type: ParameterEnum, Default: json.RawMessage(`"strict"`), EnumValues: []string{"strict", "relaxed"}},
			{Name: "label", Type: ParameterString},
		},
		RequiredData:          []DataRequirement{{ID: "finalized_ohlcv", Description: "Finalized OHLCV candles", Finality: "finalized_only", Quality: "trusted_only"}},
		SignalAvailability:    "Only after the source observation confirmation timestamp.",
		EntrySemantics:        "Enter at the next finalized candle open.",
		StopSemantics:         "Use an explicitly resolved structural stop.",
		InvalidationSemantics: "Invalidate when the confirmed structure is broken.",
		ExitSemantics:         "Use the versioned exit policy defined by the strategy.",
		UnsupportedBehavior:   "Reject unsupported market types and missing observations.",
		ImplementationID:      "cip.strategy.pattern-pullback.v1",
	}
}

func TestDefinitionValidate(t *testing.T) {
	if err := testDefinition().Validate(); err != nil {
		t.Fatalf("valid definition rejected: %v", err)
	}
}

func TestDefinitionValidateRejectsInvalidContracts(t *testing.T) {
	tests := []struct {
		name   string
		change func(*Definition)
	}{
		{"duplicate parameter", func(d *Definition) { d.Parameters = append(d.Parameters, d.Parameters[0]) }},
		{"invalid timeframe", func(d *Definition) { d.Timeframes = []string{"hourly"} }},
		{"invalid direction", func(d *Definition) { d.Directions = []string{"buy"} }},
		{"invalid default", func(d *Definition) { d.Parameters[0].Default = json.RawMessage("1.5") }},
		{"inverted bounds", func(d *Definition) {
			low, high := 10.0, 1.0
			d.Parameters[0].Minimum = &low
			d.Parameters[0].Maximum = &high
		}},
		{"duplicate data requirement", func(d *Definition) { d.RequiredData = append(d.RequiredData, d.RequiredData[0]) }},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			definition := testDefinition()
			test.change(&definition)
			if err := definition.Validate(); err == nil {
				t.Fatal("expected invalid definition to be rejected")
			}
		})
	}
}

func TestNormalizeParametersAppliesDefaultsAndCanonicalizes(t *testing.T) {
	definition := testDefinition()
	first, firstFingerprint, err := definition.NormalizeParameters(json.RawMessage(`{"threshold":1.5,"lookback":20}`))
	if err != nil {
		t.Fatalf("normalize first input: %v", err)
	}
	second, secondFingerprint, err := definition.NormalizeParameters(json.RawMessage(`{"lookback":20.0,"threshold":1.50}`))
	if err == nil {
		t.Fatal("integer parameter accepted a decimal token")
	}
	second, secondFingerprint, err = definition.NormalizeParameters(json.RawMessage(`{"lookback":20,"threshold":1.50}`))
	if err != nil {
		t.Fatalf("normalize second input: %v", err)
	}
	if string(first) != string(second) || firstFingerprint != secondFingerprint {
		t.Fatalf("equivalent parameters differ: %s (%s) vs %s (%s)", first, firstFingerprint, second, secondFingerprint)
	}
	if !strings.Contains(string(first), `"enabled":true`) || !strings.Contains(string(first), `"mode":"strict"`) {
		t.Fatalf("defaults were not resolved: %s", first)
	}
}

func TestNormalizeParametersRejectsUnknownDuplicateAndInvalidValues(t *testing.T) {
	tests := []struct{ name, input string }{
		{"unknown", `{"lookback":20,"threshold":1.5,"extra":1}`},
		{"duplicate key", `{"lookback":20,"lookback":21,"threshold":1.5}`},
		{"below minimum", `{"lookback":1,"threshold":1.5}`},
		{"above maximum", `{"lookback":101,"threshold":1.5}`},
		{"wrong type", `{"lookback":"20","threshold":1.5}`},
		{"invalid enum", `{"lookback":20,"threshold":1.5,"mode":"guess"}`},
		{"not object", `[20,1.5]`},
		{"trailing JSON", `{"lookback":20,"threshold":1.5} {"x":1}`},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if _, _, err := testDefinition().NormalizeParameters(json.RawMessage(test.input)); err == nil {
				t.Fatal("expected invalid parameters to be rejected")
			}
		})
	}
}

func TestNormalizeParametersRequiresMissingRequiredValueWithoutDefault(t *testing.T) {
	definition := testDefinition()
	definition.Parameters[0].Default = nil
	if _, _, err := definition.NormalizeParameters(json.RawMessage(`{"threshold":1.5}`)); err == nil {
		t.Fatal("missing required parameter accepted")
	}
}

func TestNormalizeParametersFingerprintIsStable(t *testing.T) {
	definition := testDefinition()
	_, fingerprintA, err := definition.NormalizeParameters(json.RawMessage(`{"lookback":25,"threshold":2}`))
	if err != nil {
		t.Fatal(err)
	}
	_, fingerprintB, err := definition.NormalizeParameters(json.RawMessage(`{"threshold":2.0,"lookback":25}`))
	if err != nil {
		t.Fatal(err)
	}
	if fingerprintA != fingerprintB {
		t.Fatalf("fingerprints differ: %s != %s", fingerprintA, fingerprintB)
	}
}
