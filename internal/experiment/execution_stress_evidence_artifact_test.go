package experiment

import (
	"strings"
	"testing"
)

func TestExecutionStressEvidenceArtifactBindsEveryScenarioSource(t *testing.T) {
	plan, err := BuildExecutionStressPlan("baseline", []string{"stress-b", "stress-a"})
	if err != nil {
		t.Fatal(err)
	}
	scenarios := []ExecutionStressScenario{
		{ID: "stress-a", RunID: "stress-a", InputFingerprint: strings.Repeat("1", 64), ResultFingerprint: strings.Repeat("2", 64), NonCostInputFingerprint: strings.Repeat("3", 64), CostPolicyFingerprint: strings.Repeat("4", 64), NetPnL: "-12.5", Adverse: true, AmbiguousOHLCRule: "stop_first"},
		{ID: "stress-b", RunID: "stress-b", InputFingerprint: strings.Repeat("5", 64), ResultFingerprint: strings.Repeat("6", 64), NonCostInputFingerprint: strings.Repeat("3", 64), CostPolicyFingerprint: strings.Repeat("7", 64), NetPnL: "-20", Adverse: true, AmbiguousOHLCRule: "stop_first"},
	}
	artifact, err := BuildExecutionStressEvidenceArtifact("00000000-0000-4000-8000-000000000001", plan, strings.Repeat("8", 64), strings.Repeat("9", 64), strings.Repeat("3", 64), strings.Repeat("a", 64), "10", scenarios)
	if err != nil {
		t.Fatal(err)
	}
	if err := artifact.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	artifact.Scenarios[0].NetPnL = "999"
	if err := artifact.Validate(); err == nil {
		t.Fatal("tampered scenario should invalidate artifact")
	}
}

func TestExecutionStressEvidenceArtifactRejectsUnboundOrOptimisticScenario(t *testing.T) {
	plan, err := BuildExecutionStressPlan("baseline", []string{"stress-a", "stress-b"})
	if err != nil {
		t.Fatal(err)
	}
	scenarios := []ExecutionStressScenario{
		{ID: "stress-a", RunID: "stress-a", InputFingerprint: strings.Repeat("1", 64), ResultFingerprint: strings.Repeat("2", 64), NonCostInputFingerprint: strings.Repeat("3", 64), CostPolicyFingerprint: strings.Repeat("4", 64), NetPnL: "1", Adverse: true, AmbiguousOHLCRule: "stop_first"},
		{ID: "wrong-id", RunID: "wrong-id", InputFingerprint: strings.Repeat("5", 64), ResultFingerprint: strings.Repeat("6", 64), NonCostInputFingerprint: strings.Repeat("3", 64), CostPolicyFingerprint: strings.Repeat("7", 64), NetPnL: "-1", Adverse: true, AmbiguousOHLCRule: "stop_first"},
	}
	if _, err := BuildExecutionStressEvidenceArtifact("exp", plan, strings.Repeat("8", 64), strings.Repeat("9", 64), strings.Repeat("3", 64), strings.Repeat("a", 64), "0", scenarios); err == nil {
		t.Fatal("scenario not bound to plan should be rejected")
	}
	scenarios[1].ID, scenarios[1].RunID = "stress-b", "stress-b"
	scenarios[0].AmbiguousOHLCRule = "best_price"
	if _, err := BuildExecutionStressEvidenceArtifact("exp", plan, strings.Repeat("8", 64), strings.Repeat("9", 64), strings.Repeat("3", 64), strings.Repeat("a", 64), "0", scenarios); err == nil {
		t.Fatal("non-conservative collision rule should be rejected")
	}
}
