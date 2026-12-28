package experiment

import (
	"errors"
	"reflect"
	"testing"

	"github.com/Fatih918/crypto-tools/internal/backtest"
	"github.com/Fatih918/crypto-tools/internal/strategy"
)

func parameterSensitivityFixture(t *testing.T) (Plan, SelectionArtifact, strategy.Definition) {
	t.Helper()
	plan, split, policy, evidence := selectionFixture(t)
	artifact, err := BuildSelectionArtifact(plan, split, policy, evidence)
	if err != nil {
		t.Fatalf("build selection artifact: %v", err)
	}
	return plan, artifact, experimentDefinition()
}

func TestBuildParameterSensitivityPlanIsDeterministicAndOneFactorAtATime(t *testing.T) {
	plan, artifact, definition := parameterSensitivityFixture(t)
	dimensions := []ParameterSensitivityDimension{
		{Name: "threshold", Step: "0.25"},
		{Name: "window", Step: "1"},
	}
	first, err := BuildParameterSensitivityPlan(plan, artifact, definition, dimensions)
	if err != nil {
		t.Fatalf("build sensitivity plan: %v", err)
	}
	reversed := []ParameterSensitivityDimension{dimensions[1], dimensions[0]}
	second, err := BuildParameterSensitivityPlan(plan, artifact, definition, reversed)
	if err != nil {
		t.Fatalf("build reordered sensitivity plan: %v", err)
	}
	if first.Fingerprint != second.Fingerprint {
		t.Fatal("dimension input order changed sensitivity plan fingerprint")
	}
	if len(first.Candidates) != 4 {
		t.Fatalf("candidate count=%d, want four one-factor neighbors", len(first.Candidates))
	}
	if first.Baseline.TrialID != artifact.Selection.SelectedTrialID ||
		first.Baseline.ValidationRunID == "" ||
		first.Baseline.ResultFingerprint == "" ||
		first.Baseline.InputFingerprint == "" {
		t.Fatalf("baseline evidence reference is incomplete: %+v", first.Baseline)
	}
	if first.Candidates[0].ParameterName != "threshold" ||
		first.Candidates[0].Direction != SensitivityLower ||
		first.Candidates[1].ParameterName != "threshold" ||
		first.Candidates[1].Direction != SensitivityUpper ||
		first.Candidates[2].ParameterName != "window" ||
		first.Candidates[2].Direction != SensitivityLower ||
		first.Candidates[3].ParameterName != "window" ||
		first.Candidates[3].Direction != SensitivityUpper {
		t.Fatalf("unexpected deterministic candidate order: %+v", first.Candidates)
	}
	if err := ValidateParameterSensitivityPlan(first, plan, artifact, definition); err != nil {
		t.Fatalf("validate rebuilt sensitivity plan: %v", err)
	}
}

func TestParameterSensitivityInputChangesOnlyParametersWithinValidationRange(t *testing.T) {
	plan, artifact, definition := parameterSensitivityFixture(t)
	sensitivity, err := BuildParameterSensitivityPlan(plan, artifact, definition, []ParameterSensitivityDimension{
		{Name: "window", Step: "1"},
		{Name: "threshold", Step: "0.25"},
	})
	if err != nil {
		t.Fatal(err)
	}
	baseline, err := plan.InputForTrial(sensitivity.Baseline.TrialOrdinal)
	if err != nil {
		t.Fatal(err)
	}
	baseline.Range = sensitivity.ValidationRange
	if baselineFingerprint, _ := backtest.FingerprintBacktestInput(baseline); baselineFingerprint != sensitivity.Baseline.InputFingerprint {
		t.Fatal("baseline input does not match selected validation evidence")
	}
	for _, candidate := range sensitivity.Candidates {
		input, err := sensitivity.InputForCandidate(plan, candidate.Ordinal)
		if err != nil {
			t.Fatalf("reconstruct candidate %d: %v", candidate.Ordinal, err)
		}
		if input.Range != sensitivity.ValidationRange {
			t.Fatalf("candidate range=%+v, want validation range %+v", input.Range, sensitivity.ValidationRange)
		}
		nonParameter := baseline
		nonParameter.Strategy.Parameters = input.Strategy.Parameters
		if !reflect.DeepEqual(input, nonParameter) {
			t.Fatalf("candidate %d changed non-parameter M13 assumptions", candidate.Ordinal)
		}
		if string(input.Strategy.Parameters) == string(baseline.Strategy.Parameters) {
			t.Fatalf("candidate %d did not perturb strategy parameters", candidate.Ordinal)
		}
	}
	_ = artifact
}

func TestBuildParameterSensitivityPlanRejectsInvalidDimensions(t *testing.T) {
	plan, artifact, definition := parameterSensitivityFixture(t)
	cases := []struct {
		name       string
		dimensions []ParameterSensitivityDimension
	}{
		{name: "unknown parameter", dimensions: []ParameterSensitivityDimension{{Name: "unknown", Step: "1"}}},
		{name: "non numeric parameter", dimensions: []ParameterSensitivityDimension{{Name: "enabled", Step: "1"}}},
		{name: "duplicate parameter", dimensions: []ParameterSensitivityDimension{{Name: "window", Step: "1"}, {Name: "window", Step: "2"}}},
		{name: "zero step", dimensions: []ParameterSensitivityDimension{{Name: "window", Step: "0"}}},
		{name: "non canonical step", dimensions: []ParameterSensitivityDimension{{Name: "window", Step: "1.0"}}},
		{name: "fractional integer step", dimensions: []ParameterSensitivityDimension{{Name: "window", Step: "0.5"}}},
		{name: "no in-bound neighbor", dimensions: []ParameterSensitivityDimension{{Name: "window", Step: "100"}}},
		{name: "missing dimensions", dimensions: nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := BuildParameterSensitivityPlan(plan, artifact, definition, tc.dimensions); err == nil {
				t.Fatal("invalid sensitivity dimensions were accepted")
			}
		})
	}
}

func TestBuildParameterSensitivityPlanRejectsTamperedSelectionAndResourceOverflow(t *testing.T) {
	plan, artifact, definition := parameterSensitivityFixture(t)
	tampered := artifact
	tampered.Fingerprint = "0000000000000000000000000000000000000000000000000000000000000000"
	if _, err := BuildParameterSensitivityPlan(plan, tampered, definition, []ParameterSensitivityDimension{{Name: "window", Step: "1"}}); err == nil {
		t.Fatal("tampered selection artifact was accepted")
	}
	plan.Limits.MaxTotalCandles = 300
	_, err := BuildParameterSensitivityPlan(plan, artifact, definition, []ParameterSensitivityDimension{
		{Name: "window", Step: "1"},
		{Name: "threshold", Step: "0.25"},
	})
	if !errors.Is(err, ErrExperimentTooLarge) {
		t.Fatalf("resource overflow error=%v, want ErrExperimentTooLarge", err)
	}
}

func TestParameterSensitivityInputRejectsTamperedCandidateEvenWithRehashedEnvelope(t *testing.T) {
	plan, artifact, definition := parameterSensitivityFixture(t)
	sensitivity, err := BuildParameterSensitivityPlan(plan, artifact, definition, []ParameterSensitivityDimension{{Name: "window", Step: "1"}})
	if err != nil {
		t.Fatal(err)
	}
	sensitivity.Candidates[0].Parameters = []byte(`{"enabled":true,"threshold":1,"window":999}`)
	sensitivity.Fingerprint, err = fingerprintParameterSensitivityPlan(sensitivity)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sensitivity.InputForCandidate(plan, 0); err == nil {
		t.Fatal("tampered candidate parameters were accepted after envelope rehash")
	}
	if err := ValidateParameterSensitivityPlan(sensitivity, plan, artifact, definition); err == nil {
		t.Fatal("semantically altered sensitivity plan passed source rebuild validation")
	}
}
