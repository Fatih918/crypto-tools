package experiment

import (
	"strings"
	"testing"
	"time"

	"github.com/Fatih918/crypto-tools/internal/backtest"
)

func selectionFixture(t *testing.T) (Plan, LeakageSafeSplit, SelectionPolicy, []TrialSelectionEvidence) {
	t.Helper()
	plan, err := BuildPlan(experimentDefinition(), validExperimentInput(t), validGrid(), 100, DefaultResourceLimits())
	if err != nil {
		t.Fatalf("build plan: %v", err)
	}
	source, err := BuildChronologicalSplit(
		plan.DatasetFingerprint,
		plan.BaseInput.Range,
		plan.BaseInput.Scopes,
		DefaultSplitRatios(),
	)
	if err != nil {
		t.Fatalf("build chronological split: %v", err)
	}
	split, err := ApplyPurgeEmbargo(source, PurgeEmbargoPolicy{PurgeDuration: time.Hour, EmbargoDuration: time.Hour})
	if err != nil {
		t.Fatalf("apply purge/embargo: %v", err)
	}
	policy := SelectionPolicy{
		ID: "validation-net-return", Version: 1,
		PrimaryMetric: SelectionMetricTotalReturnPercent, Direction: SelectionMaximize,
		MinTrainSamples: 5, MinValidationSamples: 5,
		MaxValidationDrawdownPct: "20", MaxValidationExposurePct: "100",
	}
	executionFingerprint, err := selectionExecutionFingerprint(plan.BaseInput)
	if err != nil {
		t.Fatal(err)
	}
	candidates := make([]TrialSelectionEvidence, 0, len(plan.Trials))
	for i, trial := range plan.Trials {
		train := selectionEvidence(plan, split, trial, PartitionTrain, executionFingerprint, "2")
		validationReturn := []string{"5", "10", "10", "3"}[i]
		validation := selectionEvidence(plan, split, trial, PartitionValidation, executionFingerprint, validationReturn)
		candidates = append(candidates, TrialSelectionEvidence{
			TrialID: trial.ID, Ordinal: trial.Ordinal,
			ParameterFingerprint: trial.ParameterFingerprint, Status: TrialSucceeded,
			Train: &train, Validation: &validation,
		})
	}
	return plan, split, policy, candidates
}

func selectionEvidence(
	plan Plan,
	split LeakageSafeSplit,
	trial Trial,
	partitionName PartitionName,
	executionFingerprint string,
	totalReturn string,
) PartitionSelectionEvidence {
	var partition LeakageSafePartition
	for _, item := range split.Partitions {
		if item.Name == partitionName {
			partition = item
			break
		}
	}
	input, _ := plan.InputForTrial(trial.Ordinal)
	input.Range = partition.UsableRange
	inputFingerprint, _ := backtest.FingerprintBacktestInput(input)
	resultFingerprint := strings.Repeat("b", 64)
	metrics := backtest.PerformanceMetrics{
		Policy:                plan.BaseInput.Performance,
		TradeMetricsStatus:    backtest.MetricAvailable,
		TradeCount:            10,
		NetExpectancyPerTrade: "1.5",
		AverageRealizedR:      "1.2",
		ProfitFactorStatus:    backtest.MetricAvailable,
		ProfitFactor:          "2.5",
		TotalReturnPercent:    totalReturn,
		MaxDrawdownPercent:    "5",
		ExposurePercent:       "20",
	}
	samples := make([]SampleWindow, 0, 10)
	for i := 0; i < 10; i++ {
		start := partition.UsableRange.Start.Add(time.Duration(i*3) * time.Hour)
		samples = append(samples, SampleWindow{
			SampleID:     trial.ID + "-" + string(partitionName) + "-" + string(rune('a'+i)),
			Partition:    partitionName,
			FeatureRange: UTCInterval{Start: start, End: start.Add(time.Hour)},
			AvailableAt:  start.Add(time.Hour),
			OutcomeRange: UTCInterval{Start: start.Add(time.Hour), End: start.Add(2 * time.Hour)},
		})
	}
	validation, _ := ValidateSampleWindows(split, samples)
	return PartitionSelectionEvidence{
		Partition:                       partitionName,
		RunID:                           "run-" + trial.ID + "-" + string(partitionName),
		ResultFingerprint:               resultFingerprint,
		InputFingerprint:                inputFingerprint,
		Range:                           partition.UsableRange,
		DatasetFingerprint:              plan.DatasetFingerprint,
		Strategy:                        plan.Strategy,
		ImplementationID:                plan.ImplementationID,
		ParameterFingerprint:            trial.ParameterFingerprint,
		ExecutionAssumptionsFingerprint: executionFingerprint,
		EngineVersion:                   plan.BaseInput.EngineVersion,
		PerformancePolicy:               plan.BaseInput.Performance,
		SampleValidation:                validation,
		Metrics:                         metrics,
	}
}

func TestBuildSelectionUsesValidationMetricAndStableTieBreak(t *testing.T) {
	plan, split, policy, candidates := selectionFixture(t)
	first, err := BuildSelection(plan, split, policy, candidates)
	if err != nil {
		t.Fatalf("build selection: %v", err)
	}
	if first.SelectedTrialID == "" {
		t.Fatal("expected one selected trial")
	}
	var tied []string
	for _, candidate := range candidates {
		if candidate.Validation.Metrics.TotalReturnPercent == "10" {
			tied = append(tied, candidate.TrialID)
		}
	}
	if len(tied) != 2 {
		t.Fatalf("expected two tied candidates, got %d", len(tied))
	}
	if tied[1] < tied[0] {
		tied[0], tied[1] = tied[1], tied[0]
	}
	if first.SelectedTrialID != tied[0] {
		t.Fatalf("selected %q, want stable lexical tie-break %q", first.SelectedTrialID, tied[0])
	}
	reversed := append([]TrialSelectionEvidence(nil), candidates...)
	for i, j := 0, len(reversed)-1; i < j; i, j = i+1, j-1 {
		reversed[i], reversed[j] = reversed[j], reversed[i]
	}
	second, err := BuildSelection(plan, split, policy, reversed)
	if err != nil {
		t.Fatal(err)
	}
	if first.Fingerprint != second.Fingerprint || first.SelectedTrialID != second.SelectedTrialID {
		t.Fatal("candidate input order changed deterministic selection")
	}
}

func TestBuildSelectionPreservesTerminalFailuresAsIneligible(t *testing.T) {
	plan, split, policy, candidates := selectionFixture(t)
	candidates[0].Status = TrialFailed
	candidates[0].FailureReason = "permanent strategy input error"
	candidates[0].Train = nil
	candidates[0].Validation = nil
	result, err := BuildSelection(plan, split, policy, candidates)
	if err != nil {
		t.Fatalf("build selection with failed trial: %v", err)
	}
	if result.Decisions[0].Eligible || !strings.Contains(result.Decisions[0].Reason, "failed") {
		t.Fatalf("failed trial was not retained as ineligible: %+v", result.Decisions[0])
	}
}

func TestBuildSelectionRejectsIncompleteOrNonTerminalCandidateSet(t *testing.T) {
	plan, split, policy, candidates := selectionFixture(t)
	if _, err := BuildSelection(plan, split, policy, candidates[:len(candidates)-1]); err == nil {
		t.Fatal("missing trial outcome accepted")
	}
	candidates[0].Status = "running"
	if _, err := BuildSelection(plan, split, policy, candidates); err == nil {
		t.Fatal("non-terminal trial accepted")
	}
}

func TestBuildSelectionRejectsMismatchedEvidenceIdentity(t *testing.T) {
	plan, split, policy, candidates := selectionFixture(t)
	candidates[0].Validation.DatasetFingerprint = strings.Repeat("d", 64)
	if _, err := BuildSelection(plan, split, policy, candidates); err == nil {
		t.Fatal("dataset-mismatched evidence accepted")
	}
	_, split, policy, candidates = selectionFixture(t)
	candidates[0].Train.Range.End = candidates[0].Train.Range.End.Add(time.Hour)
	if _, err := BuildSelection(plan, split, policy, candidates); err == nil {
		t.Fatal("range-mismatched train evidence accepted")
	}
}

func TestBuildSelectionMakesRejectedProvenanceIneligible(t *testing.T) {
	plan, split, policy, candidates := selectionFixture(t)
	validation := &candidates[0].Validation.SampleValidation
	validation.Rejected = append(validation.Rejected, SampleWindowRejection{
		SampleID: "rejected-validation-sample", Partition: PartitionValidation,
		Reason: "outcome crosses validation boundary",
	})
	validation.Counts[1].Rejected++
	fingerprint, err := fingerprintSampleWindowValidation(*validation)
	if err != nil {
		t.Fatal(err)
	}
	validation.Fingerprint = fingerprint
	candidates[0].Validation.Metrics.TradeCount++

	result, err := BuildSelection(plan, split, policy, candidates)
	if err != nil {
		t.Fatalf("build selection with rejected provenance: %v", err)
	}
	decision := result.Decisions[0]
	if decision.Eligible || decision.Reason != "sample provenance rejected outcomes; aggregate metrics cannot isolate accepted samples" {
		t.Fatalf("candidate with rejected outcome provenance was not excluded: %+v", decision)
	}
	if decision.ValidationRejectedSamples != 1 {
		t.Fatalf("rejected sample count = %d, want 1", decision.ValidationRejectedSamples)
	}
}

func TestBuildSelectionRejectsMetricTradeCountMismatch(t *testing.T) {
	plan, split, policy, candidates := selectionFixture(t)
	candidates[0].Validation.Metrics.TradeCount++
	if _, err := BuildSelection(plan, split, policy, candidates); err == nil {
		t.Fatal("metric trade count that does not reconcile to sample provenance was accepted")
	}
}

func TestBuildSelectionMarksCandidatesBelowSampleMinimumIneligible(t *testing.T) {
	plan, split, policy, candidates := selectionFixture(t)
	policy.MinValidationSamples = 11
	result, err := BuildSelection(plan, split, policy, candidates)
	if err != nil {
		t.Fatal(err)
	}
	for _, decision := range result.Decisions {
		if decision.TrialID == candidates[0].TrialID {
			if decision.Eligible || !strings.Contains(decision.Reason, "sample count") {
				t.Fatalf("low-sample candidate decision = %+v", decision)
			}
		}
	}
	if result.SelectedTrialID == candidates[0].TrialID {
		t.Fatal("low-sample candidate selected")
	}
}

func TestBuildSelectionMarksUnavailableMetricIneligible(t *testing.T) {
	plan, split, policy, candidates := selectionFixture(t)
	policy.PrimaryMetric = SelectionMetricProfitFactor
	candidates[0].Validation.Metrics.ProfitFactorStatus = backtest.MetricUndefined
	result, err := BuildSelection(plan, split, policy, candidates)
	if err != nil {
		t.Fatal(err)
	}
	if result.Decisions[0].Eligible || !strings.Contains(result.Decisions[0].Reason, "unavailable") {
		t.Fatalf("undefined metric candidate decision = %+v", result.Decisions[0])
	}
}

func TestBuildSelectionRejectsInvalidPolicyAndDuplicateCandidate(t *testing.T) {
	plan, split, policy, candidates := selectionFixture(t)
	policy.MaxValidationDrawdownPct = "1/2"
	if _, err := BuildSelection(plan, split, policy, candidates); err == nil {
		t.Fatal("non-decimal policy threshold accepted")
	}
	_, split, policy, candidates = selectionFixture(t)
	candidates[1].TrialID = candidates[0].TrialID
	if _, err := BuildSelection(plan, split, policy, candidates); err == nil {
		t.Fatal("duplicate candidate identity accepted")
	}
}

func TestBuildSelectionReturnsExplicitNoSelectionWhenAllCandidatesIneligible(t *testing.T) {
	plan, split, policy, candidates := selectionFixture(t)
	policy.MinValidationSamples = 100
	result, err := BuildSelection(plan, split, policy, candidates)
	if err != nil {
		t.Fatal(err)
	}
	if result.SelectedTrialID != "" {
		t.Fatalf("expected no selection, got %q", result.SelectedTrialID)
	}
	if result.NoSelectionReason == "" {
		t.Fatal("expected an explicit no-selection reason")
	}
	fingerprint, err := fingerprintSelectionResult(result)
	if err != nil || fingerprint != result.Fingerprint {
		t.Fatal("no-selection reason is not bound to the result fingerprint")
	}
	for _, decision := range result.Decisions {
		if decision.Eligible {
			t.Fatalf("candidate unexpectedly eligible: %+v", decision)
		}
	}
}

func TestBuildSelectionRejectsTamperedPlanAndSampleValidation(t *testing.T) {
	plan, split, policy, candidates := selectionFixture(t)
	plan.Fingerprint = strings.Repeat("f", 64)
	if _, err := BuildSelection(plan, split, policy, candidates); err == nil {
		t.Fatal("tampered plan fingerprint accepted")
	}
	plan, split, policy, candidates = selectionFixture(t)
	candidates[0].Validation.SampleValidation.Fingerprint = strings.Repeat("e", 64)
	if _, err := BuildSelection(plan, split, policy, candidates); err == nil {
		t.Fatal("tampered sample validation artifact accepted")
	}
}

func TestBuildSelectionSupportsMinimizeDirection(t *testing.T) {
	plan, split, policy, candidates := selectionFixture(t)
	policy.PrimaryMetric = SelectionMetricMaxDrawdownPercent
	policy.Direction = SelectionMinimize
	candidates[0].Validation.Metrics.MaxDrawdownPercent = "4"
	candidates[1].Validation.Metrics.MaxDrawdownPercent = "2"
	candidates[2].Validation.Metrics.MaxDrawdownPercent = "3"
	candidates[3].Validation.Metrics.MaxDrawdownPercent = "5"
	result, err := BuildSelection(plan, split, policy, candidates)
	if err != nil {
		t.Fatal(err)
	}
	if result.SelectedTrialID != candidates[1].TrialID {
		t.Fatalf("minimize selected %q, want %q", result.SelectedTrialID, candidates[1].TrialID)
	}
}

func TestBuildSelectionRejectsTerminalStatusWithPartitionEvidence(t *testing.T) {
	plan, split, policy, candidates := selectionFixture(t)
	candidates[0].Status = TrialCancelled
	candidates[0].FailureReason = "cancelled by operator"
	if _, err := BuildSelection(plan, split, policy, candidates); err == nil {
		t.Fatal("cancelled trial with partition evidence was accepted")
	}
}

func TestBuildSelectionRejectsSuccessfulTrialWithFailureReason(t *testing.T) {
	plan, split, policy, candidates := selectionFixture(t)
	candidates[0].FailureReason = "stale failure reason"
	if _, err := BuildSelection(plan, split, policy, candidates); err == nil {
		t.Fatal("successful trial with failure reason was accepted")
	}
}

func TestBuildSelectionRejectsOversizedFailureReason(t *testing.T) {
	plan, split, policy, candidates := selectionFixture(t)
	candidates[0].Status = TrialFailed
	candidates[0].FailureReason = strings.Repeat("x", 2049)
	candidates[0].Train, candidates[0].Validation = nil, nil
	if _, err := BuildSelection(plan, split, policy, candidates); err == nil {
		t.Fatal("oversized terminal failure reason was accepted")
	}
}

func TestBuildSelectionRejectsMalformedSampleValidationRecords(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*SampleWindowValidation)
	}{
		{
			name: "duplicate sample ID",
			mutate: func(v *SampleWindowValidation) {
				v.Accepted[1].SampleID = v.Accepted[0].SampleID
			},
		},
		{
			name: "negative count",
			mutate: func(v *SampleWindowValidation) {
				v.Counts[1].Accepted = -1
			},
		},
		{
			name: "wrong partition",
			mutate: func(v *SampleWindowValidation) {
				v.Accepted[0].Partition = PartitionTrain
			},
		},
		{
			name: "rejected sample without reason",
			mutate: func(v *SampleWindowValidation) {
				v.Rejected = append(v.Rejected, SampleWindowRejection{
					SampleID: "rejected-without-reason", Partition: PartitionValidation,
				})
				v.Counts[1].Rejected++
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			plan, split, policy, candidates := selectionFixture(t)
			validation := &candidates[0].Validation.SampleValidation
			tc.mutate(validation)
			fingerprint, err := fingerprintSampleWindowValidation(*validation)
			if err != nil {
				t.Fatal(err)
			}
			validation.Fingerprint = fingerprint
			if _, err := BuildSelection(plan, split, policy, candidates); err == nil {
				t.Fatal("malformed sample-validation artifact was accepted")
			}
		})
	}
}

func TestBuildSelectionRejectsInvalidMetricStructure(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*backtest.PerformanceMetrics)
	}{
		{
			name:   "invalid trade count",
			mutate: func(m *backtest.PerformanceMetrics) { m.TradeCount = -1 },
		},
		{
			name:   "trade metric status mismatch",
			mutate: func(m *backtest.PerformanceMetrics) { m.TradeMetricsStatus = backtest.MetricUnavailable },
		},
		{
			name:   "invalid required decimal",
			mutate: func(m *backtest.PerformanceMetrics) { m.MaxDrawdownPercent = "NaN" },
		},
		{
			name:   "invalid available trade metric",
			mutate: func(m *backtest.PerformanceMetrics) { m.NetExpectancyPerTrade = "" },
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			plan, split, policy, candidates := selectionFixture(t)
			tc.mutate(&candidates[0].Validation.Metrics)
			if _, err := BuildSelection(plan, split, policy, candidates); err == nil {
				t.Fatal("invalid metric structure was accepted")
			}
		})
	}
}

func TestBuildSelectionRejectsTamperedNormalizedTrialParameters(t *testing.T) {
	plan, split, policy, candidates := selectionFixture(t)
	plan.Trials[0].Parameters = []byte(`{"tampered":true}`)
	if _, err := BuildSelection(plan, split, policy, candidates); err == nil {
		t.Fatal("trial parameters that do not match their immutable fingerprint were accepted")
	}
}

func TestBuildSelectionRejectsNonDeterministicTrialID(t *testing.T) {
	plan, split, policy, candidates := selectionFixture(t)
	plan.Trials[0].ID = "unexpected-trial-id"
	if _, err := BuildSelection(plan, split, policy, candidates); err == nil {
		t.Fatal("trial ID that does not derive from the plan fingerprint was accepted")
	}
}
