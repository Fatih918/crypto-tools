package experiment

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/Fatih918/crypto-tools/internal/backtest"
)

func TestBuildParameterInteractionPlanIsDeterministicAndChangesExactlyTwoParameters(t *testing.T) {
	parent, artifact, definition := parameterSensitivityFixture(t)
	sensitivity, err := BuildParameterSensitivityPlan(parent, artifact, definition, []ParameterSensitivityDimension{
		{Name: "threshold", Step: "0.25"}, {Name: "window", Step: "1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	pairs := []ParameterInteractionPair{{First: "window", Second: "threshold"}}
	first, err := BuildParameterInteractionPlan(parent, artifact, sensitivity, definition, pairs)
	if err != nil {
		t.Fatalf("build interaction plan: %v", err)
	}
	second, err := BuildParameterInteractionPlan(parent, artifact, sensitivity, definition, []ParameterInteractionPair{{First: "threshold", Second: "window"}})
	if err != nil {
		t.Fatal(err)
	}
	if first.Fingerprint != second.Fingerprint {
		t.Fatal("pair order changed deterministic fingerprint")
	}
	if len(first.Candidates) != 4 {
		t.Fatalf("candidate count=%d, want 4", len(first.Candidates))
	}
	baseline, err := parent.InputForTrial(sensitivity.Baseline.TrialOrdinal)
	if err != nil {
		t.Fatal(err)
	}
	baseline.Range = sensitivity.ValidationRange
	for _, candidate := range first.Candidates {
		input := baseline
		input.Strategy.Parameters = candidate.Parameters
		if input.Range != sensitivity.ValidationRange {
			t.Fatal("interaction escaped validation range")
		}
		inputFingerprint, err := backtest.FingerprintBacktestInput(input)
		if err != nil {
			t.Fatal(err)
		}
		if inputFingerprint != candidate.InputFingerprint {
			t.Fatalf("candidate input fingerprint=%s, recomputed=%s", candidate.InputFingerprint, inputFingerprint)
		}
		values, err := decodeJSONObject(candidate.Parameters)
		if err != nil {
			t.Fatal(err)
		}
		baseValues, err := decodeJSONObject(baseline.Strategy.Parameters)
		if err != nil {
			t.Fatal(err)
		}
		changed := 0
		for name, value := range values {
			if string(value) != string(baseValues[name]) {
				changed++
			}
		}
		if changed != 2 {
			t.Fatalf("candidate %s changed %d parameters, want exactly 2", candidate.ID, changed)
		}
		if candidate.ID == "" || candidate.ParameterFingerprint == "" || candidate.InputFingerprint == "" {
			t.Fatal("candidate identity incomplete")
		}
	}
	if err := ValidateParameterInteractionPlan(first, parent, artifact, sensitivity, definition); err != nil {
		t.Fatal(err)
	}
}

func TestBuildParameterInteractionPlanRejectsInvalidPairsAndTampering(t *testing.T) {
	parent, artifact, definition := parameterSensitivityFixture(t)
	sensitivity, err := BuildParameterSensitivityPlan(parent, artifact, definition, []ParameterSensitivityDimension{
		{Name: "threshold", Step: "0.25"}, {Name: "window", Step: "1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, pairs := range [][]ParameterInteractionPair{
		nil,
		{{First: "window", Second: "window"}},
		{{First: "missing", Second: "window"}},
		{{First: "window", Second: "threshold"}, {First: "threshold", Second: "window"}},
	} {
		if _, err := BuildParameterInteractionPlan(parent, artifact, sensitivity, definition, pairs); err == nil {
			t.Fatalf("invalid pair list accepted: %+v", pairs)
		}
	}
	plan, err := BuildParameterInteractionPlan(parent, artifact, sensitivity, definition, []ParameterInteractionPair{{First: "threshold", Second: "window"}})
	if err != nil {
		t.Fatal(err)
	}
	plan.Candidates[0].Parameters = json.RawMessage(`{"threshold":999,"window":999,"enabled":true}`)
	plan.Fingerprint, err = fingerprintParameterInteractionPlan(plan)
	if err != nil {
		t.Fatal(err)
	}
	if err := ValidateParameterInteractionPlan(plan, parent, artifact, sensitivity, definition); err == nil {
		t.Fatal("tampered interaction candidate accepted after envelope rehash")
	}
}

func TestParameterInteractionBudgetsRejectCandidateAndCandleOverflow(t *testing.T) {
	parent, _, _ := parameterSensitivityFixture(t)

	t.Run("candidate count", func(t *testing.T) {
		bounded := parent
		bounded.Limits.MaxTrials = 2
		err := validateParameterInteractionBudgets(4, bounded)
		if !errors.Is(err, ErrExperimentTooLarge) {
			t.Fatalf("budget error=%v, want ErrExperimentTooLarge", err)
		}
	})

	t.Run("aggregate candles", func(t *testing.T) {
		bounded := parent
		bounded.Limits.MaxTotalCandles = 3 * bounded.DatasetCandleCount
		err := validateParameterInteractionBudgets(4, bounded)
		if !errors.Is(err, ErrExperimentTooLarge) {
			t.Fatalf("budget error=%v, want ErrExperimentTooLarge", err)
		}
	})

	t.Run("exact boundary accepted", func(t *testing.T) {
		bounded := parent
		bounded.Limits.MaxTrials = 4
		bounded.Limits.MaxTotalCandles = 4 * bounded.DatasetCandleCount
		if err := validateParameterInteractionBudgets(4, bounded); err != nil {
			t.Fatalf("exact budget boundary rejected: %v", err)
		}
	})
}
