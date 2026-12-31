package experiment

import (
	"strings"
	"testing"
	"time"

	"github.com/Fatih918/crypto-tools/internal/backtest"
)

func validationReportFixture(t *testing.T, succeeded bool) (ValidationProtocol, []ValidationReportEvaluation) {
	t.Helper()
	protocol := validValidationProtocol(t)
	manifests, err := expectedValidationEvaluationManifests(protocol)
	if err != nil {
		t.Fatal(err)
	}
	evaluations := make([]ValidationReportEvaluation, 0, len(manifests))
	for i, manifest := range manifests {
		evaluation := ValidationReportEvaluation{Manifest: manifest, RunStatus: "not_started"}
		if succeeded {
			runID := "run-" + manifest.EvaluationID
			resultFingerprint := strings.Repeat("b", 64)
			failedAttempt, err := BuildValidationEvaluationAttempt(manifest.EvaluationID, 1, ValidationAttemptFailed, time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC), "worker_retryable")
			if err != nil {
				t.Fatal(err)
			}
			acceptedAttempt, err := BuildValidationEvaluationAttemptWithJobID(manifest.EvaluationID, 2, ValidationAttemptAccepted, time.Date(2026, 2, 1, 0, 0, 1, 0, time.UTC), "", "00000000-0000-4000-8000-000000000001")
			if err != nil {
				t.Fatal(err)
			}
			attempts := []ValidationEvaluationAttempt{failedAttempt, acceptedAttempt}
			metrics := &backtest.PerformanceMetrics{
				Policy: backtest.DefaultPerformancePolicy(), TradeMetricsStatus: backtest.MetricAvailable,
				TradeCount: 40, MaxDrawdownPercent: "5", BenchmarkStatus: backtest.MetricAvailable,
				ExcessReturnPercent: "2",
			}
			evaluation.ManifestPersisted = true
			evaluation.RunID = runID
			evaluation.RunStatus = "succeeded"
			evaluation.ResultFingerprint = resultFingerprint
			evaluation.Metrics = metrics
			evaluation.Attempts = attempts
			evaluation.Sources = []ValidationReportSourceReference{
				{Kind: "validation_manifest", ID: manifest.EvaluationID, Fingerprint: manifest.Fingerprint},
				{Kind: "validation_attempt", ID: manifest.EvaluationID + ":1", Fingerprint: failedAttempt.Fingerprint},
				{Kind: "validation_attempt", ID: manifest.EvaluationID + ":2", Fingerprint: acceptedAttempt.Fingerprint},
				{Kind: "m13_run", ID: runID, Fingerprint: manifest.InputFingerprint},
				{Kind: "m13_result", ID: runID, Fingerprint: resultFingerprint},
			}
		} else if i == 0 {
			attempt, err := BuildValidationEvaluationAttempt(manifest.EvaluationID, 1, ValidationAttemptFailed, time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC), "queue_unavailable")
			if err != nil {
				t.Fatal(err)
			}
			evaluation.ManifestPersisted = true
			evaluation.Attempts = []ValidationEvaluationAttempt{attempt}
			evaluation.Sources = []ValidationReportSourceReference{
				{Kind: "validation_manifest", ID: manifest.EvaluationID, Fingerprint: manifest.Fingerprint},
				{Kind: "validation_attempt", ID: manifest.EvaluationID + ":1", Fingerprint: attempt.Fingerprint},
			}
		}
		evaluations = append(evaluations, evaluation)
	}
	return protocol, evaluations
}

func TestBuildValidationReportArtifactIsDeterministicAndEvidenceLinked(t *testing.T) {
	protocol, evaluations := validationReportFixture(t, true)
	policy := DefaultValidationPromotionPolicy()
	policy.RequireRobustnessDiagnostics = false
	policy.RequireUncertaintyAssessment = false
	first, err := BuildValidationReportArtifact("experiment-1", protocol, evaluations, nil, ValidationReportUncertainty{Status: "unavailable", Limitations: []string{"uncertainty evidence unavailable"}}, policy)
	if err != nil {
		t.Fatal(err)
	}
	reversed := append([]ValidationReportEvaluation(nil), evaluations...)
	for i, j := 0, len(reversed)-1; i < j; i, j = i+1, j-1 {
		reversed[i], reversed[j] = reversed[j], reversed[i]
	}
	for i := range reversed {
		for left, right := 0, len(reversed[i].Attempts)-1; left < right; left, right = left+1, right-1 {
			reversed[i].Attempts[left], reversed[i].Attempts[right] = reversed[i].Attempts[right], reversed[i].Attempts[left]
		}
		for left, right := 0, len(reversed[i].Sources)-1; left < right; left, right = left+1, right-1 {
			reversed[i].Sources[left], reversed[i].Sources[right] = reversed[i].Sources[right], reversed[i].Sources[left]
		}
	}
	second, err := BuildValidationReportArtifact("experiment-1", protocol, reversed, nil, ValidationReportUncertainty{Status: "unavailable", Limitations: []string{"uncertainty evidence unavailable"}}, policy)
	if err != nil {
		t.Fatal(err)
	}
	if first.Fingerprint != second.Fingerprint {
		t.Fatal("evaluation input ordering changed report fingerprint")
	}
	if !first.PromotionEligible {
		t.Fatalf("all passing criteria should be eligible: %+v", first.Checks)
	}
	if err := first.Validate(); err != nil {
		t.Fatalf("validate report: %v", err)
	}
}

func TestValidationReportFailsClosedForMissingRunsRobustnessAndUncertainty(t *testing.T) {
	protocol, evaluations := validationReportFixture(t, false)
	report, err := BuildValidationReportArtifact("experiment-1", protocol, evaluations, nil, ValidationReportUncertainty{Status: "unavailable", Limitations: []string{"uncertainty evidence unavailable"}}, DefaultValidationPromotionPolicy())
	if err != nil {
		t.Fatal(err)
	}
	if report.PromotionEligible {
		t.Fatal("missing evaluations and evidence must block promotion")
	}
	for _, check := range report.Checks {
		if check.Code == "all_evaluations_succeeded" && check.Status != "incomplete" {
			t.Fatalf("evaluation status: %+v", check)
		}
		if check.Code == "bias_robustness" && check.Status != "incomplete" {
			t.Fatalf("robustness status: %+v", check)
		}
		if check.Code == "uncertainty" && check.Status != "incomplete" {
			t.Fatalf("uncertainty status: %+v", check)
		}
	}
}

func TestValidationReportRequiresPersistedRunAndResultReferences(t *testing.T) {
	protocol, evaluations := validationReportFixture(t, true)
	evaluations[0].Sources = evaluations[0].Sources[:1]
	_, err := BuildValidationReportArtifact("experiment-1", protocol, evaluations, nil, ValidationReportUncertainty{Status: "unavailable", Limitations: []string{"uncertainty evidence unavailable"}}, ValidationPromotionPolicy{Version: 1, MinimumFinalTestTrades: 1, MaximumFinalTestDrawdownPct: "20", MinimumFinalTestExcessReturn: "0"})
	if err == nil {
		t.Fatal("missing result reference must be rejected")
	}
}

func TestValidationReportPromotionThresholdsAreObjective(t *testing.T) {
	protocol, evaluations := validationReportFixture(t, true)
	policy := ValidationPromotionPolicy{Version: 1, MinimumFinalTestTrades: 100, MaximumFinalTestDrawdownPct: "4", MinimumFinalTestExcessReturn: "3"}
	report, err := BuildValidationReportArtifact("experiment-1", protocol, evaluations, nil, ValidationReportUncertainty{Status: "unavailable", Limitations: []string{"uncertainty evidence unavailable"}}, policy)
	if err != nil {
		t.Fatal(err)
	}
	if report.PromotionEligible {
		t.Fatal("trade count, drawdown, and excess-return threshold failures must block promotion")
	}
}

func TestValidationReportRejectsManifestSetMismatchAndAttemptGaps(t *testing.T) {
	protocol, evaluations := validationReportFixture(t, false)
	evaluations = evaluations[:len(evaluations)-1]
	if _, err := BuildValidationReportArtifact("experiment-1", protocol, evaluations, nil, ValidationReportUncertainty{Status: "unavailable", Limitations: []string{"uncertainty evidence unavailable"}}, DefaultValidationPromotionPolicy()); err == nil {
		t.Fatal("missing protocol-declared evaluation must be rejected")
	}
	protocol, evaluations = validationReportFixture(t, false)
	evaluations[0].Attempts = []ValidationEvaluationAttempt{
		{EvaluationID: evaluations[0].Manifest.EvaluationID, AttemptNumber: 2, Outcome: ValidationAttemptFailed, ErrorCode: "failed", OccurredAt: time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC)},
	}
	if _, err := BuildValidationReportArtifact("experiment-1", protocol, evaluations, nil, ValidationReportUncertainty{Status: "unavailable", Limitations: []string{"uncertainty evidence unavailable"}}, DefaultValidationPromotionPolicy()); err == nil {
		t.Fatal("attempt history with a gap must be rejected")
	}
}

func TestValidationReportRobustnessIsBoundToFinalTestAndMissingEvidenceStaysIncomplete(t *testing.T) {
	protocol, evaluations := validationReportFixture(t, true)
	var final *ValidationReportEvaluation
	for i := range evaluations {
		if evaluations[i].Manifest.Role == ValidationRoleFinalTest {
			final = &evaluations[i]
			break
		}
	}
	if final == nil {
		t.Fatal("final-test evaluation fixture missing")
	}
	robustness := &BiasRobustnessReport{
		SchemaVersion:      BiasRobustnessSchemaVersion,
		RunID:              final.RunID,
		InputFingerprint:   final.Manifest.InputFingerprint,
		ResultFingerprint:  final.ResultFingerprint,
		DatasetFingerprint: final.Manifest.Input.Dataset.Fingerprint,
		Checks:             []BiasRobustnessCheck{{Code: "survivorship", Status: "incomplete", Reason: "point-in-time universe evidence unavailable"}},
		PromotionEligible:  false,
	}
	fingerprint, err := fingerprintBiasRobustnessReport(*robustness)
	if err != nil {
		t.Fatal(err)
	}
	robustness.Fingerprint = fingerprint
	policy := DefaultValidationPromotionPolicy()
	policy.RequireUncertaintyAssessment = false
	report, err := BuildValidationReportArtifact("experiment-1", protocol, evaluations, robustness, ValidationReportUncertainty{
		Status: "unavailable", Limitations: []string{"uncertainty unavailable"},
	}, policy)
	if err != nil {
		t.Fatalf("build report with incomplete robustness evidence: %v", err)
	}
	foundIncomplete := false
	for _, check := range report.Checks {
		if check.Code == "bias_robustness" && check.Status == "incomplete" {
			foundIncomplete = true
		}
		if check.Code == "bias_robustness" && check.Status == "fail" {
			t.Fatalf("missing evidence was incorrectly represented as a confirmed failure: %+v", check)
		}
	}
	if !foundIncomplete || report.PromotionEligible {
		t.Fatalf("missing robustness evidence must remain incomplete and block promotion: %+v", report.Checks)
	}
	robustness.RunID = "unrelated-run"
	robustness.Fingerprint, err = fingerprintBiasRobustnessReport(*robustness)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := BuildValidationReportArtifact("experiment-1", protocol, evaluations, robustness, ValidationReportUncertainty{
		Status: "unavailable", Limitations: []string{"uncertainty unavailable"},
	}, policy); err == nil {
		t.Fatal("robustness report from an unrelated run must be rejected")
	}
}
