package experiment

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/Fatih918/crypto-tools/internal/backtest"
)

func selectionPlanFixture(t *testing.T) (Plan, LeakageSafeSplit) {
	t.Helper()
	input := validExperimentInput(t)
	plan, err := BuildPlan(experimentDefinition(), input, []ParameterGridDimension{
		{Name: "window", Values: []json.RawMessage{json.RawMessage("3"), json.RawMessage("5")}},
		{Name: "threshold", Values: []json.RawMessage{json.RawMessage("1.0")}},
	}, 100, DefaultResourceLimits())
	if err != nil {
		t.Fatal(err)
	}
	start := input.Range.Start
	source, err := BuildChronologicalSplit(input.Dataset.Fingerprint, splitRange(start, 400),
		input.Scopes, DefaultSplitRatios())
	if err != nil {
		t.Fatal(err)
	}
	split, err := ApplyPurgeEmbargo(source, PurgeEmbargoPolicy{
		PurgeDuration: time.Hour, EmbargoDuration: time.Hour,
	})
	if err != nil {
		t.Fatal(err)
	}
	return plan, split
}

func selectionPartitionFixture(t *testing.T, plan Plan, split LeakageSafeSplit, trial Trial, partitionName PartitionName, returnPercent string, executionFingerprint string) *SelectionPartitionEvidence {
	t.Helper()
	index := 0
	if partitionName == PartitionValidation {
		index = 1
	}
	partition := split.Partitions[index]
	start := partition.UsableRange.Start
	window := sampleWindow(string(partitionName)+"-sample", partitionName,
		start, start.Add(time.Hour), start.Add(time.Hour),
		start.Add(time.Hour), start.Add(2*time.Hour))
	validation, err := ValidateSampleWindows(split, []SampleWindow{window})
	if err != nil {
		t.Fatal(err)
	}
	metrics := backtest.PerformanceMetrics{
		Policy:                backtest.DefaultPerformancePolicy(),
		TradeCount:            1,
		TradeMetricsStatus:    backtest.MetricAvailable,
		BenchmarkStatus:       backtest.MetricUnavailable,
		ProfitFactorStatus:    backtest.MetricAvailable,
		TotalReturnPercent:    returnPercent,
		NetExpectancyPerTrade: "2.5",
		AverageRealizedR:      "1.25",
		ProfitFactor:          "1.5",
		MaxDrawdownPercent:    "5",
		ExposurePercent:       "20",
	}
	partitionInput, err := plan.InputForTrial(trial.Ordinal)
	if err != nil {
		t.Fatal(err)
	}
	partitionInput.Range = partition.UsableRange
	inputFingerprint, err := backtest.FingerprintBacktestInput(partitionInput)
	if err != nil {
		t.Fatal(err)
	}
	return &SelectionPartitionEvidence{
		Partition:                partitionName,
		BacktestRunID:            "run-" + string(partitionName) + "-" + trial.ID,
		BacktestInputFingerprint: inputFingerprint,
		ResultFingerprint:        strings.Repeat("b", 64),
		PlanFingerprint:          plan.Fingerprint,
		TrialID:                  trial.ID,
		ParameterFingerprint:     trial.ParameterFingerprint,
		DatasetFingerprint:       plan.DatasetFingerprint,
		SplitFingerprint:         split.Fingerprint,
		ExecutionFingerprint:     executionFingerprint,
		Range:                    partition.UsableRange,
		SampleValidation:         validation,
		Metrics:                  metrics,
	}
}

func selectionEvidenceFixture(t *testing.T, plan Plan, split LeakageSafeSplit, returns []string) []SelectionTrialEvidence {
	t.Helper()
	executionFingerprint := strings.Repeat("c", 64)
	evidence := make([]SelectionTrialEvidence, 0, len(plan.Trials))
	for i, trial := range plan.Trials {
		evidence = append(evidence, SelectionTrialEvidence{
			TrialID:    trial.ID,
			Status:     TrialSucceeded,
			Train:      selectionPartitionFixture(t, plan, split, trial, PartitionTrain, "1", executionFingerprint),
			Validation: selectionPartitionFixture(t, plan, split, trial, PartitionValidation, returns[i], executionFingerprint),
		})
	}
	return evidence
}

func validSelectionPolicy() SelectionPolicy {
	return SelectionPolicy{
		SchemaVersion:            SelectionPolicySchemaVersion,
		ID:                       "test.validation-return",
		Version:                  1,
		PrimaryMetric:            SelectionMetricTotalReturnPercent,
		Direction:                SelectionMaximize,
		MinimumTrainSamples:      1,
		MinimumValidationSamples: 1,
	}
}

func TestSelectParametersRanksValidationEvidenceAndFreezesFingerprint(t *testing.T) {
	plan, split := selectionPlanFixture(t)
	evidence := selectionEvidenceFixture(t, plan, split, []string{"10", "12"})
	result, err := SelectParameters(plan, split, validSelectionPolicy(), evidence)
	if err != nil {
		t.Fatalf("select parameters: %v", err)
	}
	if result.SelectedTrialID != plan.Trials[1].ID {
		t.Fatalf("selected %q, want validation winner %q", result.SelectedTrialID, plan.Trials[1].ID)
	}
	if result.Fingerprint == "" || len(result.Candidates) != 2 || !result.Candidates[1].Eligible {
		t.Fatalf("selection artifact incomplete: %+v", result)
	}
	if result.Candidates[1].ValidationMetric != "12" {
		t.Fatalf("validation metric = %q, want original exact decimal 12", result.Candidates[1].ValidationMetric)
	}
}

func TestSelectParametersIsIndependentOfCandidateInputOrder(t *testing.T) {
	plan, split := selectionPlanFixture(t)
	evidence := selectionEvidenceFixture(t, plan, split, []string{"10", "12"})
	first, err := SelectParameters(plan, split, validSelectionPolicy(), evidence)
	if err != nil {
		t.Fatal(err)
	}
	evidence[0], evidence[1] = evidence[1], evidence[0]
	second, err := SelectParameters(plan, split, validSelectionPolicy(), evidence)
	if err != nil {
		t.Fatal(err)
	}
	if first.Fingerprint != second.Fingerprint || first.SelectedTrialID != second.SelectedTrialID {
		t.Fatalf("candidate input order changed selection: %+v vs %+v", first, second)
	}
}

func TestSelectParametersUsesStableTrialIDForTies(t *testing.T) {
	plan, split := selectionPlanFixture(t)
	evidence := selectionEvidenceFixture(t, plan, split, []string{"10.0", "10"})
	result, err := SelectParameters(plan, split, validSelectionPolicy(), evidence)
	if err != nil {
		t.Fatal(err)
	}
	want := plan.Trials[0].ID
	if plan.Trials[1].ID < want {
		want = plan.Trials[1].ID
	}
	if result.SelectedTrialID != want {
		t.Fatalf("tie selected %q, want stable lexical trial ID %q", result.SelectedTrialID, want)
	}
}

func TestSelectParametersPreservesTerminalFailuresAsIneligible(t *testing.T) {
	plan, split := selectionPlanFixture(t)
	evidence := selectionEvidenceFixture(t, plan, split, []string{"10", "12"})
	evidence[0] = SelectionTrialEvidence{TrialID: plan.Trials[0].ID, Status: TrialFailed, FailureReason: "strategy execution failed"}
	result, err := SelectParameters(plan, split, validSelectionPolicy(), evidence)
	if err != nil {
		t.Fatal(err)
	}
	if result.Candidates[0].Eligible || result.Candidates[0].IneligibleReason != "strategy execution failed" {
		t.Fatalf("failed trial was not retained as ineligible: %+v", result.Candidates[0])
	}
	if result.SelectedTrialID != plan.Trials[1].ID {
		t.Fatalf("unexpected selected trial %q", result.SelectedTrialID)
	}
}

func TestSelectParametersReturnsExplicitNoSelectionWhenNoCandidateEligible(t *testing.T) {
	plan, split := selectionPlanFixture(t)
	evidence := selectionEvidenceFixture(t, plan, split, []string{"10", "12"})
	policy := validSelectionPolicy()
	policy.MinimumValidationSamples = 2
	result, err := SelectParameters(plan, split, policy, evidence)
	if err != nil {
		t.Fatal(err)
	}
	if result.SelectedTrialID != "" || result.NoSelectionReason == "" {
		t.Fatalf("expected explicit no-selection result: %+v", result)
	}
}

func TestSelectParametersRejectsIncompleteOrNonTerminalCandidateSet(t *testing.T) {
	plan, split := selectionPlanFixture(t)
	base := selectionEvidenceFixture(t, plan, split, []string{"10", "12"})
	tests := []struct {
		name     string
		evidence []SelectionTrialEvidence
	}{
		{"missing trial", base[:1]},
		{"non-terminal", func() []SelectionTrialEvidence {
			v := append([]SelectionTrialEvidence(nil), base...)
			v[0].Status = "running"
			return v
		}()},
		{"failed without reason", func() []SelectionTrialEvidence {
			v := append([]SelectionTrialEvidence(nil), base...)
			v[0] = SelectionTrialEvidence{TrialID: plan.Trials[0].ID, Status: TrialFailed}
			return v
		}()},
		{"duplicate trial", append(append([]SelectionTrialEvidence(nil), base...), base[0])},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if _, err := SelectParameters(plan, split, validSelectionPolicy(), test.evidence); err == nil {
				t.Fatal("expected candidate set validation to fail closed")
			}
		})
	}
}

func TestSelectParametersRejectsDatasetSplitExecutionAndPartitionMismatch(t *testing.T) {
	plan, split := selectionPlanFixture(t)
	base := selectionEvidenceFixture(t, plan, split, []string{"10", "12"})
	tests := []struct {
		name   string
		mutate func([]SelectionTrialEvidence)
	}{
		{"dataset mismatch", func(v []SelectionTrialEvidence) { v[0].Validation.DatasetFingerprint = strings.Repeat("d", 64) }},
		{"split mismatch", func(v []SelectionTrialEvidence) { v[0].Validation.SplitFingerprint = strings.Repeat("d", 64) }},
		{"execution mismatch", func(v []SelectionTrialEvidence) { v[0].Validation.ExecutionFingerprint = strings.Repeat("d", 64) }},
		{"partition input mismatch", func(v []SelectionTrialEvidence) { v[0].Validation.BacktestInputFingerprint = strings.Repeat("d", 64) }},
		{"test partition evidence", func(v []SelectionTrialEvidence) { v[0].Validation.Partition = PartitionTest }},
		{"result fingerprint missing", func(v []SelectionTrialEvidence) { v[0].Validation.ResultFingerprint = "" }},
		{"sample validation tampered", func(v []SelectionTrialEvidence) {
			v[0].Validation.SampleValidation.Fingerprint = strings.Repeat("d", 64)
		}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			evidence := selectionEvidenceFixture(t, plan, split, []string{"10", "12"})
			test.mutate(evidence)
			if _, err := SelectParameters(plan, split, validSelectionPolicy(), evidence); err == nil {
				t.Fatal("expected mismatched evidence to fail closed")
			}
		})
	}
}

func TestSelectParametersAppliesValidationConstraintsAndMetricAvailability(t *testing.T) {
	plan, split := selectionPlanFixture(t)
	tests := []struct {
		name         string
		mutate       func(*SelectionPolicy, []SelectionTrialEvidence)
		wantSelected string
	}{
		{"drawdown limit", func(p *SelectionPolicy, e []SelectionTrialEvidence) { p.MaximumValidationDrawdownPercent = "4" }, ""},
		{"unavailable metric", func(p *SelectionPolicy, e []SelectionTrialEvidence) {
			p.PrimaryMetric = SelectionMetricProfitFactor
			e[0].Validation.Metrics.ProfitFactorStatus = backtest.MetricUndefined
			e[1].Validation.Metrics.ProfitFactorStatus = backtest.MetricUndefined
		}, ""},
		{"minimize direction", func(p *SelectionPolicy, e []SelectionTrialEvidence) { p.Direction = SelectionMinimize }, plan.Trials[0].ID},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			evidence := selectionEvidenceFixture(t, plan, split, []string{"10", "12"})
			policy := validSelectionPolicy()
			test.mutate(&policy, evidence)
			result, err := SelectParameters(plan, split, policy, evidence)
			if err != nil {
				t.Fatal(err)
			}
			if result.SelectedTrialID != test.wantSelected {
				t.Fatalf("selected %q, want %q; result=%+v", result.SelectedTrialID, test.wantSelected, result)
			}
		})
	}
}

func TestSelectionPolicyRejectsInvalidDefinitionsAndDecimalBounds(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*SelectionPolicy)
	}{
		{"unknown metric", func(p *SelectionPolicy) { p.PrimaryMetric = "win_rate" }},
		{"invalid direction", func(p *SelectionPolicy) { p.Direction = "best" }},
		{"zero minimum samples", func(p *SelectionPolicy) { p.MinimumTrainSamples = 0 }},
		{"negative drawdown", func(p *SelectionPolicy) { p.MaximumValidationDrawdownPercent = "-1" }},
		{"non-decimal exposure", func(p *SelectionPolicy) { p.MaximumValidationExposurePercent = "NaN" }},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			policy := validSelectionPolicy()
			test.mutate(&policy)
			if err := policy.Validate(); err == nil {
				t.Fatal("expected invalid selection policy to be rejected")
			}
		})
	}
}

func TestSelectParametersRejectsTamperedPlanFingerprint(t *testing.T) {
	plan, split := selectionPlanFixture(t)
	plan.Fingerprint = strings.Repeat("f", 64)
	evidence := selectionEvidenceFixture(t, plan, split, []string{"10", "12"})
	if _, err := SelectParameters(plan, split, validSelectionPolicy(), evidence); err == nil {
		t.Fatal("tampered plan fingerprint must be rejected")
	}
}

func TestSelectParametersMakesRejectedOutcomeSamplesIneligible(t *testing.T) {
	plan, split := selectionPlanFixture(t)
	evidence := selectionEvidenceFixture(t, plan, split, []string{"10", "12"})
	validationRange := split.Partitions[1].UsableRange
	rejected := sampleWindow("rejected-validation", PartitionValidation,
		validationRange.End.Add(-2*time.Hour), validationRange.End, validationRange.End,
		validationRange.End, validationRange.End.Add(time.Hour))
	validation, err := ValidateSampleWindows(split, []SampleWindow{rejected})
	if err != nil {
		t.Fatal(err)
	}
	evidence[0].Validation.SampleValidation = validation
	result, err := SelectParameters(plan, split, validSelectionPolicy(), evidence)
	if err != nil {
		t.Fatal(err)
	}
	if result.Candidates[0].Eligible ||
		result.Candidates[0].IneligibleReason != "sample provenance rejected outcomes; aggregate metrics cannot isolate accepted samples" {
		t.Fatalf("rejected sample candidate was not made ineligible: %+v", result.Candidates[0])
	}
	if result.Candidates[0].ValidationSampleValidationFingerprint != validation.Fingerprint {
		t.Fatal("selection artifact did not bind the rejected sample validation artifact")
	}
}

func TestSelectParametersRejectsMetricTradeCountMismatch(t *testing.T) {
	plan, split := selectionPlanFixture(t)
	evidence := selectionEvidenceFixture(t, plan, split, []string{"10", "12"})
	evidence[0].Validation.Metrics.TradeCount++
	if _, err := SelectParameters(plan, split, validSelectionPolicy(), evidence); err == nil {
		t.Fatal("metric trade count that does not reconcile to sample provenance was accepted")
	}
}

func TestSelectParametersRevalidatesAcceptedSampleIntervals(t *testing.T) {
	plan, split := selectionPlanFixture(t)
	evidence := selectionEvidenceFixture(t, plan, split, []string{"10", "12"})
	accepted := evidence[0].Validation.SampleValidation.Accepted[0]
	accepted.FeatureRange.Start = split.Partitions[1].UsableRange.Start.Add(-time.Hour)
	evidence[0].Validation.SampleValidation.Accepted[0] = accepted
	fingerprint, err := fingerprintSampleWindowValidation(evidence[0].Validation.SampleValidation)
	if err != nil {
		t.Fatal(err)
	}
	evidence[0].Validation.SampleValidation.Fingerprint = fingerprint
	if _, err := SelectParameters(plan, split, validSelectionPolicy(), evidence); err == nil {
		t.Fatal("accepted sample outside the usable range was trusted because its artifact was re-fingerprinted")
	}
}

func TestSelectParametersRejectsSplitOutsidePlanSourceRange(t *testing.T) {
	plan, split := selectionPlanFixture(t)
	split.Partitions[2].SourceRange.End = split.Partitions[2].SourceRange.End.Add(time.Hour)
	split.Fingerprint, _ = fingerprintLeakageSafeSplit(split)
	evidence := selectionEvidenceFixture(t, plan, split, []string{"10", "12"})
	if _, err := SelectParameters(plan, split, validSelectionPolicy(), evidence); err == nil {
		t.Fatal("split extending beyond the immutable plan range was accepted")
	}
}
