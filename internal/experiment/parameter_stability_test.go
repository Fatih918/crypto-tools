package experiment

import (
	"errors"
	"strings"
	"testing"

	"github.com/Fatih918/crypto-tools/internal/backtest"
)

func stabilityFixture(t *testing.T) (Plan, SelectionArtifact, ParameterSensitivityPlan, SensitivityStabilityEvidence, []SensitivityCandidateOutcome, SensitivityStabilityPolicy) {
	t.Helper()
	parent, artifact, definition := parameterSensitivityFixture(t)
	sensitivity, err := BuildParameterSensitivityPlan(parent, artifact, definition, []ParameterSensitivityDimension{
		{Name: "threshold", Step: "0.25"}, {Name: "window", Step: "1"},
	})
	if err != nil {
		t.Fatalf("build sensitivity plan: %v", err)
	}
	var baselineReference *SelectionPartitionReference
	for i := range artifact.Candidates {
		if artifact.Candidates[i].TrialID == sensitivity.Baseline.TrialID {
			baselineReference = artifact.Candidates[i].Validation
			break
		}
	}
	if baselineReference == nil {
		t.Fatal("fixture baseline validation reference missing")
	}
	baselineMetrics := backtest.PerformanceMetrics{
		Policy:             backtest.DefaultPerformancePolicy(),
		TotalReturnPercent: "10",
		MaxDrawdownPercent: "5",
	}
	baseline := SensitivityStabilityEvidence{
		RunID:                       baselineReference.RunID,
		ResultFingerprint:           baselineReference.ResultFingerprint,
		InputFingerprint:            baselineReference.InputFingerprint,
		SampleValidationFingerprint: baselineReference.SampleValidationFingerprint,
		AcceptedSamples:             baselineReference.AcceptedSamples,
		RejectedSamples:             baselineReference.RejectedSamples,
		Metrics:                     baselineMetrics,
	}
	outcomes := make([]SensitivityCandidateOutcome, 0, len(sensitivity.Candidates))
	for _, candidate := range sensitivity.Candidates {
		metrics := baselineMetrics
		evidence := &SensitivityStabilityEvidence{
			RunID:                       "candidate-run-" + candidate.ID,
			ResultFingerprint:           strings.Repeat("c", 64),
			InputFingerprint:            candidate.InputFingerprint,
			SampleValidationFingerprint: strings.Repeat("d", 64),
			AcceptedSamples:             8,
			RejectedSamples:             2,
			Metrics:                     metrics,
		}
		outcomes = append(outcomes, SensitivityCandidateOutcome{
			CandidateID: candidate.ID, Status: TrialSucceeded, Evidence: evidence,
		})
	}
	policy := SensitivityStabilityPolicy{
		Version:                       ParameterStabilityPolicyVersion,
		MinimumAcceptedSamples:        5,
		MinimumCoveragePercent:        "75",
		PlateauReturnTolerancePercent: "1",
		PlateauDrawdownTolerancePct:   "1",
		CliffReturnDropPercent:        "5",
		CliffDrawdownIncreasePercent:  "3",
		InstabilityReturnGainPercent:  "5",
	}
	return parent, artifact, sensitivity, baseline, outcomes, policy
}

func buildStabilityReport(t *testing.T, parent Plan, artifact SelectionArtifact, sensitivity ParameterSensitivityPlan, baseline SensitivityStabilityEvidence, outcomes []SensitivityCandidateOutcome, policy SensitivityStabilityPolicy) ParameterStabilityReport {
	t.Helper()
	_, _, definition := parameterSensitivityFixture(t)
	report, err := BuildParameterStabilityReport(parent, artifact, sensitivity, definition, baseline, outcomes, policy)
	if err != nil {
		t.Fatalf("build parameter stability report: %v", err)
	}
	return report
}

func TestBuildParameterStabilityReportClassifiesPlateauDeterministically(t *testing.T) {
	parent, artifact, sensitivity, baseline, outcomes, policy := stabilityFixture(t)
	first := buildStabilityReport(t, parent, artifact, sensitivity, baseline, outcomes, policy)
	second := buildStabilityReport(t, parent, artifact, sensitivity, baseline, outcomes, policy)
	if first.Fingerprint != second.Fingerprint {
		t.Fatal("identical evidence changed stability report fingerprint")
	}
	if first.Classification != StabilityStablePlateau || first.PlateauCount != len(sensitivity.Candidates) {
		t.Fatalf("classification=%q plateau=%d, want stable plateau for all candidates", first.Classification, first.PlateauCount)
	}
	if first.CandidateCount != len(sensitivity.Candidates) || first.EvaluatedCount != len(sensitivity.Candidates) || first.InsufficientCount != 0 {
		t.Fatalf("unexpected report counts: %+v", first)
	}
	if err := ValidateParameterStabilityReport(first, parent, artifact, sensitivity, experimentDefinition(), baseline, outcomes); err != nil {
		t.Fatalf("validate stability report: %v", err)
	}
}

func TestBuildParameterStabilityReportClassifiesCliffAndSelectionInstability(t *testing.T) {
	t.Run("cliff", func(t *testing.T) {
		parent, artifact, sensitivity, baseline, outcomes, policy := stabilityFixture(t)
		outcomes[0].Evidence.Metrics.TotalReturnPercent = "4"
		report := buildStabilityReport(t, parent, artifact, sensitivity, baseline, outcomes, policy)
		if report.Classification != StabilityCliff || report.CliffCount != 1 {
			t.Fatalf("classification=%q cliff count=%d", report.Classification, report.CliffCount)
		}
		if report.Candidates[0].TotalReturnDeltaPercent != "-6" {
			t.Fatalf("return delta=%q, want -6", report.Candidates[0].TotalReturnDeltaPercent)
		}
	})
	t.Run("selection instability", func(t *testing.T) {
		parent, artifact, sensitivity, baseline, outcomes, policy := stabilityFixture(t)
		outcomes[0].Evidence.Metrics.TotalReturnPercent = "16"
		report := buildStabilityReport(t, parent, artifact, sensitivity, baseline, outcomes, policy)
		if report.Classification != StabilitySelectionInstability || report.SelectionInstabilityCount != 1 {
			t.Fatalf("classification=%q instability count=%d", report.Classification, report.SelectionInstabilityCount)
		}
	})
	t.Run("drawdown cliff", func(t *testing.T) {
		parent, artifact, sensitivity, baseline, outcomes, policy := stabilityFixture(t)
		outcomes[0].Evidence.Metrics.MaxDrawdownPercent = "8"
		report := buildStabilityReport(t, parent, artifact, sensitivity, baseline, outcomes, policy)
		if report.Candidates[0].Classification != StabilityCliff {
			t.Fatalf("candidate classification=%q, want cliff", report.Candidates[0].Classification)
		}
	})
}

func TestBuildParameterStabilityReportPreservesFailedAndInsufficientEvidence(t *testing.T) {
	t.Run("failed candidate remains visible", func(t *testing.T) {
		parent, artifact, sensitivity, baseline, outcomes, policy := stabilityFixture(t)
		outcomes[0].Status = TrialFailed
		outcomes[0].FailureReason = "worker exhausted retries"
		outcomes[0].Evidence = nil
		report := buildStabilityReport(t, parent, artifact, sensitivity, baseline, outcomes, policy)
		if report.Classification != StabilityInsufficientEvidence || report.InsufficientCount != 1 ||
			report.Candidates[0].Status != TrialFailed ||
			!strings.Contains(report.Candidates[0].Reason, "worker exhausted retries") {
			t.Fatalf("failed candidate was hidden or misclassified: %+v", report)
		}
		if report.CandidateCount != len(sensitivity.Candidates) {
			t.Fatal("failed candidate was dropped from report")
		}
	})
	t.Run("sample count below policy", func(t *testing.T) {
		parent, artifact, sensitivity, baseline, outcomes, policy := stabilityFixture(t)
		outcomes[0].Evidence.AcceptedSamples = 4
		outcomes[0].Evidence.RejectedSamples = 6
		report := buildStabilityReport(t, parent, artifact, sensitivity, baseline, outcomes, policy)
		if report.Candidates[0].Classification != StabilityInsufficientEvidence || report.InsufficientCount != 1 {
			t.Fatalf("low sample candidate was classified: %+v", report.Candidates[0])
		}
		if report.Candidates[0].CoveragePercent != "40" {
			t.Fatalf("low-sample coverage=%q, want visible 40 percent", report.Candidates[0].CoveragePercent)
		}
	})
	t.Run("coverage below policy", func(t *testing.T) {
		parent, artifact, sensitivity, baseline, outcomes, policy := stabilityFixture(t)
		policy.MinimumCoveragePercent = "90"
		report := buildStabilityReport(t, parent, artifact, sensitivity, baseline, outcomes, policy)
		if report.Candidates[0].Classification != StabilityInsufficientEvidence {
			t.Fatalf("low coverage candidate classification=%q", report.Candidates[0].Classification)
		}
		if report.Candidates[0].CoveragePercent != "80" {
			t.Fatalf("coverage=%q, want visible 80 percent", report.Candidates[0].CoveragePercent)
		}
	})
}

func TestBuildParameterStabilityReportRejectsIncompleteOrTamperedEvidence(t *testing.T) {
	parent, artifact, sensitivity, baseline, outcomes, policy := stabilityFixture(t)
	_, _, definition := parameterSensitivityFixture(t)
	if _, err := BuildParameterStabilityReport(parent, artifact, sensitivity, definition, baseline, outcomes[:len(outcomes)-1], policy); !errors.Is(err, ErrInvalidExperiment) {
		t.Fatalf("missing candidate outcome error=%v", err)
	}
	duplicate := append([]SensitivityCandidateOutcome(nil), outcomes...)
	duplicate[1].CandidateID = duplicate[0].CandidateID
	if _, err := BuildParameterStabilityReport(parent, artifact, sensitivity, definition, baseline, duplicate, policy); !errors.Is(err, ErrInvalidExperiment) {
		t.Fatalf("duplicate candidate outcome error=%v", err)
	}
	tamperedBaseline := baseline
	tamperedBaseline.ResultFingerprint = strings.Repeat("e", 64)
	if _, err := BuildParameterStabilityReport(parent, artifact, sensitivity, definition, tamperedBaseline, outcomes, policy); !errors.Is(err, ErrInvalidExperiment) {
		t.Fatalf("tampered baseline error=%v", err)
	}
	tamperedCandidate := append([]SensitivityCandidateOutcome(nil), outcomes...)
	tamperedCandidate[0].Evidence = new(SensitivityStabilityEvidence)
	*tamperedCandidate[0].Evidence = *outcomes[0].Evidence
	tamperedCandidate[0].Evidence.InputFingerprint = strings.Repeat("f", 64)
	if _, err := BuildParameterStabilityReport(parent, artifact, sensitivity, definition, baseline, tamperedCandidate, policy); !errors.Is(err, ErrInvalidExperiment) {
		t.Fatalf("tampered candidate input error=%v", err)
	}
	wrongPolicy := append([]SensitivityCandidateOutcome(nil), outcomes...)
	wrongPolicy[0].Evidence = new(SensitivityStabilityEvidence)
	*wrongPolicy[0].Evidence = *outcomes[0].Evidence
	wrongPolicy[0].Evidence.Metrics.Policy = backtest.PerformancePolicy{ID: "other", Version: 1}
	if _, err := BuildParameterStabilityReport(parent, artifact, sensitivity, definition, baseline, wrongPolicy, policy); !errors.Is(err, ErrInvalidExperiment) {
		t.Fatalf("incomparable performance policy error=%v", err)
	}
}

func TestSensitivityStabilityPolicyRejectsAmbiguousThresholds(t *testing.T) {
	_, _, _, _, _, policy := stabilityFixture(t)
	cases := []SensitivityStabilityPolicy{
		{Version: 1, MinimumAcceptedSamples: 0},
		func() SensitivityStabilityPolicy { p := policy; p.MinimumCoveragePercent = "101"; return p }(),
		func() SensitivityStabilityPolicy { p := policy; p.CliffReturnDropPercent = "1"; return p }(),
		func() SensitivityStabilityPolicy { p := policy; p.InstabilityReturnGainPercent = "0"; return p }(),
		func() SensitivityStabilityPolicy { p := policy; p.PlateauDrawdownTolerancePct = "-1"; return p }(),
	}
	for i, item := range cases {
		if err := item.Validate(); !errors.Is(err, ErrInvalidExperiment) {
			t.Fatalf("policy case %d error=%v, want ErrInvalidExperiment", i, err)
		}
	}
}

func TestValidateParameterStabilityReportRejectsRehashedClassificationTampering(t *testing.T) {
	parent, artifact, sensitivity, baseline, outcomes, policy := stabilityFixture(t)
	report := buildStabilityReport(t, parent, artifact, sensitivity, baseline, outcomes, policy)
	report.Classification = StabilityCliff
	report.Fingerprint, _ = fingerprintParameterStabilityReport(report)
	if err := ValidateParameterStabilityReport(report, parent, artifact, sensitivity, experimentDefinition(), baseline, outcomes); err == nil {
		t.Fatal("rehashed but false classification was accepted")
	}
}
