package experiment

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/Fatih918/crypto-tools/internal/backtest"
)

func validationRange(startDay, endDay int) backtest.EvaluationRange {
	return backtest.EvaluationRange{
		Start: time.Date(2026, time.January, startDay, 0, 0, 0, 0, time.UTC),
		End:   time.Date(2026, time.January, endDay, 0, 0, 0, 0, time.UTC),
	}
}

func validValidationProtocol(t *testing.T) ValidationProtocol {
	t.Helper()
	input := validExperimentInput(t)
	input.Range = backtest.EvaluationRange{
		Start: time.Date(2026, time.January, 1, 0, 0, 0, 0, time.UTC),
		End:   time.Date(2026, time.February, 1, 0, 0, 0, 0, time.UTC),
	}
	walkForward := []WalkForwardEvaluationWindow{
		{
			ID:              "wf-01",
			TrainingRange:   validationRange(15, 17),
			ValidationRange: validationRange(17, 18),
			TestRange:       validationRange(18, 20),
		},
		{
			ID:              "wf-02",
			TrainingRange:   validationRange(15, 20),
			ValidationRange: validationRange(20, 21),
			TestRange:       validationRange(21, 23),
		},
	}
	protocol, err := BuildValidationProtocol(
		input,
		EvaluationWindow{ID: "development", Range: validationRange(1, 8)},
		EvaluationWindow{ID: "validation", Range: validationRange(8, 15)},
		walkForward,
		EvaluationWindow{ID: "final_test", Range: validationRange(23, 31)},
	)
	if err != nil {
		t.Fatalf("build validation protocol: %v", err)
	}
	return protocol
}

func TestBuildValidationProtocolIsDeterministicAndSortsWalkForwardWindows(t *testing.T) {
	first := validValidationProtocol(t)
	input := first.BaseInput
	reversed := append([]WalkForwardEvaluationWindow(nil), first.WalkForward...)
	reversed[0], reversed[1] = reversed[1], reversed[0]
	second, err := BuildValidationProtocol(
		input, first.Development, first.Validation, reversed, first.FinalTest,
	)
	if err != nil {
		t.Fatalf("build reordered validation protocol: %v", err)
	}
	if first.Fingerprint != second.Fingerprint {
		t.Fatalf("walk-forward input order changed protocol fingerprint: %s != %s", first.Fingerprint, second.Fingerprint)
	}
	if first.WalkForward[0].ID != "wf-01" || first.WalkForward[1].ID != "wf-02" {
		t.Fatalf("walk-forward windows were not canonicalized: %+v", first.WalkForward)
	}
	if err := first.Validate(); err != nil {
		t.Fatalf("validate built protocol: %v", err)
	}
}

func TestBuildValidationProtocolRejectsTemporalLeakage(t *testing.T) {
	base := validValidationProtocol(t)
	tests := []struct {
		name        string
		development EvaluationWindow
		validation  EvaluationWindow
		walkForward []WalkForwardEvaluationWindow
		finalTest   EvaluationWindow
	}{
		{
			name:        "development overlaps validation",
			development: EvaluationWindow{ID: "development", Range: validationRange(1, 10)},
			validation:  base.Validation, walkForward: base.WalkForward, finalTest: base.FinalTest,
		},
		{
			name:        "walk-forward overlaps validation",
			development: base.Development, validation: base.Validation,
			walkForward: []WalkForwardEvaluationWindow{{
				ID: "wf-01", TrainingRange: validationRange(14, 17),
				ValidationRange: validationRange(17, 18), TestRange: validationRange(18, 20),
			}},
			finalTest: base.FinalTest,
		},
		{
			name:        "walk-forward test overlaps final test",
			development: base.Development, validation: base.Validation,
			walkForward: []WalkForwardEvaluationWindow{{
				ID: "wf-01", TrainingRange: validationRange(15, 17),
				ValidationRange: validationRange(17, 18), TestRange: validationRange(22, 25),
			}},
			finalTest: base.FinalTest,
		},
		{
			name:        "walk-forward train overlaps its validation",
			development: base.Development, validation: base.Validation,
			walkForward: []WalkForwardEvaluationWindow{{
				ID: "wf-01", TrainingRange: validationRange(15, 18),
				ValidationRange: validationRange(17, 19), TestRange: validationRange(19, 20),
			}},
			finalTest: base.FinalTest,
		},
		{
			name:        "walk-forward validation overlaps prior test",
			development: base.Development, validation: base.Validation,
			walkForward: []WalkForwardEvaluationWindow{
				{ID: "wf-01", TrainingRange: validationRange(15, 17), ValidationRange: validationRange(17, 18), TestRange: validationRange(18, 20)},
				{ID: "wf-02", TrainingRange: validationRange(15, 19), ValidationRange: validationRange(19, 21), TestRange: validationRange(21, 23)},
			},
			finalTest: base.FinalTest,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := BuildValidationProtocol(
				base.BaseInput, test.development, test.validation, test.walkForward, test.finalTest,
			)
			if err == nil {
				t.Fatal("expected temporal leakage to be rejected")
			}
		})
	}
}

func TestValidationEvaluationManifestUsesOnlyProtocolDeclaredInputs(t *testing.T) {
	protocol := validValidationProtocol(t)
	manifest, err := BuildValidationEvaluationManifest(protocol, ValidationRoleWalkForwardTest, "wf-01")
	if err != nil {
		t.Fatalf("build walk-forward test manifest: %v", err)
	}
	if manifest.Input.Range != protocol.WalkForward[0].TestRange {
		t.Fatalf("manifest range = %+v, want %+v", manifest.Input.Range, protocol.WalkForward[0].TestRange)
	}
	if manifest.InputFingerprint == protocol.BaseInputFingerprint {
		t.Fatal("partition-scoped input must have its own fingerprint")
	}
	if !strings.HasPrefix(manifest.EvaluationID, "evaluation_") || manifest.Fingerprint == "" || manifest.ParameterFingerprint == "" {
		t.Fatalf("evaluation identity is incomplete: %+v", manifest)
	}
	if err := manifest.Validate(protocol); err != nil {
		t.Fatalf("validate evaluation manifest: %v", err)
	}

	tampered := manifest
	tampered.Input.Range = validationRange(19, 21)
	if err := tampered.Validate(protocol); err == nil {
		t.Fatal("tampered evaluation range must fail protocol validation")
	}
}

func TestValidationEvaluationManifestIdentityChangesWithProtocolOrRole(t *testing.T) {
	protocol := validValidationProtocol(t)
	development, err := BuildValidationEvaluationManifest(protocol, ValidationRoleDevelopment, "development")
	if err != nil {
		t.Fatal(err)
	}
	validation, err := BuildValidationEvaluationManifest(protocol, ValidationRoleValidation, "validation")
	if err != nil {
		t.Fatal(err)
	}
	if development.EvaluationID == validation.EvaluationID {
		t.Fatal("different roles must have different evaluation identities")
	}

	changedInput := protocol.BaseInput
	changedInput.TradingCosts = backtest.TradingCostPolicy{
		ID: "custom-validation-test-costs-v1", Version: 1, FeeRate: "0", SlippageBPS: 1,
	}
	changedProtocol, err := BuildValidationProtocol(
		changedInput, protocol.Development, protocol.Validation, protocol.WalkForward, protocol.FinalTest,
	)
	if err != nil {
		t.Fatal(err)
	}
	changed, err := BuildValidationEvaluationManifest(changedProtocol, ValidationRoleDevelopment, "development")
	if err != nil {
		t.Fatal(err)
	}
	if changed.EvaluationID == development.EvaluationID {
		t.Fatal("changed execution costs must produce a new evaluation identity")
	}
}

func TestValidationProtocolRejectsTamperedFingerprintAndUnknownRole(t *testing.T) {
	protocol := validValidationProtocol(t)
	protocol.Fingerprint = strings.Repeat("0", 64)
	if err := protocol.Validate(); err == nil {
		t.Fatal("tampered protocol fingerprint must fail")
	}

	protocol = validValidationProtocol(t)
	if _, err := BuildValidationEvaluationManifest(protocol, ValidationWindowRole("unknown"), "development"); err == nil {
		t.Fatal("unknown evaluation role must fail")
	}
}

func TestValidationProtocolFingerprintIgnoresJSONObjectKeyOrder(t *testing.T) {
	input := validExperimentInput(t)
	input.Range = backtest.EvaluationRange{
		Start: time.Date(2026, time.January, 1, 0, 0, 0, 0, time.UTC),
		End:   time.Date(2026, time.February, 1, 0, 0, 0, 0, time.UTC),
	}
	input.Strategy.Parameters = json.RawMessage(`{"z":2,"a":1}`)
	first, err := BuildValidationProtocol(
		input,
		EvaluationWindow{ID: "development", Range: validationRange(1, 8)},
		EvaluationWindow{ID: "validation", Range: validationRange(8, 15)},
		[]WalkForwardEvaluationWindow{{ID: "wf", TrainingRange: validationRange(15, 17), ValidationRange: validationRange(17, 18), TestRange: validationRange(18, 20)}},
		EvaluationWindow{ID: "final_test", Range: validationRange(20, 31)},
	)
	if err != nil {
		t.Fatal(err)
	}
	input.Strategy.Parameters = json.RawMessage(`{"a":1,"z":2}`)
	second, err := BuildValidationProtocol(
		input,
		EvaluationWindow{ID: "development", Range: validationRange(1, 8)},
		EvaluationWindow{ID: "validation", Range: validationRange(8, 15)},
		[]WalkForwardEvaluationWindow{{ID: "wf", TrainingRange: validationRange(15, 17), ValidationRange: validationRange(17, 18), TestRange: validationRange(18, 20)}},
		EvaluationWindow{ID: "final_test", Range: validationRange(20, 31)},
	)
	if err != nil {
		t.Fatal(err)
	}
	if first.Fingerprint != second.Fingerprint {
		t.Fatalf("JSON key order changed protocol fingerprint: %s != %s", first.Fingerprint, second.Fingerprint)
	}
}
