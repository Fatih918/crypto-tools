package experiment

import (
	"encoding/json"
	"testing"

	"github.com/Fatih918/crypto-tools/internal/backtest"
)

func TestBuildSelectionArtifactIsDeterministicAndStoresCompactReferences(t *testing.T) {
	plan, split, policy, candidates := selectionFixture(t)
	first, err := BuildSelectionArtifact(plan, split, policy, candidates)
	if err != nil {
		t.Fatalf("build selection artifact: %v", err)
	}
	if first.SchemaVersion != SelectionArtifactSchemaVersion ||
		first.Selection.SelectedTrialID == "" ||
		len(first.Candidates) != plan.TrialCount {
		t.Fatalf("selection artifact metadata is incomplete: %+v", first)
	}
	for index, candidate := range first.Candidates {
		if candidate.TrialID != plan.Trials[index].ID ||
			candidate.Train == nil || candidate.Validation == nil ||
			candidate.Train.Partition != PartitionTrain ||
			candidate.Validation.Partition != PartitionValidation {
			t.Fatalf("candidate %d does not contain ordered train/validation references: %+v", index, candidate)
		}
		if candidate.Train.AcceptedSamples != first.Selection.Decisions[index].TrainAcceptedSamples ||
			candidate.Validation.AcceptedSamples != first.Selection.Decisions[index].ValidationAcceptedSamples {
			t.Fatalf("candidate %d sample counts differ from frozen decision", index)
		}
	}
	reversed := append([]TrialSelectionEvidence(nil), candidates...)
	for i, j := 0, len(reversed)-1; i < j; i, j = i+1, j-1 {
		reversed[i], reversed[j] = reversed[j], reversed[i]
	}
	second, err := BuildSelectionArtifact(plan, split, policy, reversed)
	if err != nil {
		t.Fatalf("build reordered artifact: %v", err)
	}
	if first.Fingerprint != second.Fingerprint ||
		first.Selection.Fingerprint != second.Selection.Fingerprint {
		t.Fatal("candidate input order changed immutable artifact fingerprint")
	}
	if err := ValidateSelectionArtifact(first, plan); err != nil {
		t.Fatalf("validate artifact: %v", err)
	}
}

func TestValidateSelectionArtifactRejectsTampering(t *testing.T) {
	plan, split, policy, candidates := selectionFixture(t)
	artifact, err := BuildSelectionArtifact(plan, split, policy, candidates)
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name   string
		mutate func(*SelectionArtifact)
	}{
		{"plan identity", func(a *SelectionArtifact) {
			a.PlanFingerprint = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
		}},
		{"candidate run reference", func(a *SelectionArtifact) { a.Candidates[0].Train.RunID = "different-run" }},
		{"sample count", func(a *SelectionArtifact) { a.Candidates[0].Validation.AcceptedSamples++ }},
		{"partition", func(a *SelectionArtifact) { a.Candidates[0].Train.Partition = PartitionTest }},
		{"policy", func(a *SelectionArtifact) { a.Policy.Version++ }},
		{"selection result", func(a *SelectionArtifact) { a.Selection.SelectedTrialID = "other-trial" }},
		{"artifact digest", func(a *SelectionArtifact) {
			a.Fingerprint = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
		}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			encoded, err := json.Marshal(artifact)
			if err != nil {
				t.Fatal(err)
			}
			var tampered SelectionArtifact
			if err := json.Unmarshal(encoded, &tampered); err != nil {
				t.Fatal(err)
			}
			test.mutate(&tampered)
			if err := ValidateSelectionArtifact(tampered, plan); err == nil {
				t.Fatal("tampered selection artifact was accepted")
			}
		})
	}
}

func TestBuildSelectionArtifactRetainsNoSelectionAndFailedTrials(t *testing.T) {
	plan, split, policy, candidates := selectionFixture(t)
	for index := range candidates {
		candidates[index].Status = TrialFailed
		candidates[index].FailureReason = "fixture failure"
		candidates[index].Train = nil
		candidates[index].Validation = nil
	}
	artifact, err := BuildSelectionArtifact(plan, split, policy, candidates)
	if err != nil {
		t.Fatalf("build no-selection artifact: %v", err)
	}
	if artifact.Selection.SelectedTrialID != "" || artifact.Selection.NoSelectionReason == "" {
		t.Fatalf("no-selection outcome was not preserved: %+v", artifact.Selection)
	}
	for _, candidate := range artifact.Candidates {
		if candidate.Status != TrialFailed || candidate.Train != nil || candidate.Validation != nil {
			t.Fatalf("failed candidate evidence was not retained correctly: %+v", candidate)
		}
	}
}

func TestBuildSelectionArtifactRetainsSuccessfulZeroTradeCandidateAsIneligible(t *testing.T) {
	plan, split, policy, candidates := selectionFixture(t)
	emptyValidation, err := ValidateSampleWindows(split, nil)
	if err != nil {
		t.Fatalf("validate empty sample set: %v", err)
	}
	for _, evidence := range []*PartitionSelectionEvidence{candidates[0].Train, candidates[0].Validation} {
		evidence.SampleValidation = emptyValidation
		evidence.Metrics.TradeCount = 0
		evidence.Metrics.TradeMetricsStatus = backtest.MetricUnavailable
		evidence.Metrics.ProfitFactorStatus = backtest.MetricUnavailable
	}
	artifact, err := BuildSelectionArtifact(plan, split, policy, candidates)
	if err != nil {
		t.Fatalf("build artifact with zero-trade successful candidate: %v", err)
	}
	if artifact.Candidates[0].Train.AcceptedSamples != 0 ||
		artifact.Candidates[0].Train.RejectedSamples != 0 ||
		artifact.Candidates[0].Validation.AcceptedSamples != 0 ||
		artifact.Candidates[0].Validation.RejectedSamples != 0 {
		t.Fatalf("zero-trade evidence was not retained explicitly: %+v", artifact.Candidates[0])
	}
	if artifact.Selection.Decisions[0].Eligible {
		t.Fatal("zero-trade candidate became eligible despite minimum sample policy")
	}
	if err := ValidateSelectionArtifact(artifact, plan); err != nil {
		t.Fatalf("validate zero-trade selection artifact: %v", err)
	}
}
