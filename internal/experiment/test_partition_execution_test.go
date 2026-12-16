package experiment

import (
	"strings"
	"testing"
)

func TestBuildTestPartitionExecutionRequiresFrozenSelectedArtifact(t *testing.T) {
	plan, split, policy, candidates := selectionFixture(t)
	artifact, err := BuildSelectionArtifact(plan, split, policy, candidates)
	if err != nil {
		t.Fatalf("build selection artifact: %v", err)
	}

	execution, input, err := BuildTestPartitionExecution(plan, artifact)
	if err != nil {
		t.Fatalf("build test execution: %v", err)
	}
	var testPartition LeakageSafePartition
	for _, partition := range split.Partitions {
		if partition.Name == PartitionTest {
			testPartition = partition
			break
		}
	}
	if execution.SchemaVersion != TestPartitionExecutionSchemaVersion ||
		execution.SelectionArtifactFingerprint != artifact.Fingerprint ||
		execution.SelectedTrialID != artifact.Selection.SelectedTrialID ||
		execution.PlanFingerprint != plan.Fingerprint ||
		execution.DatasetFingerprint != plan.DatasetFingerprint ||
		execution.SplitFingerprint != split.Fingerprint {
		t.Fatalf("test execution identity is not bound to frozen selection: %+v", execution)
	}
	if input.Range != testPartition.UsableRange || execution.Range != testPartition.UsableRange ||
		execution.CandleCount != testPartition.CandleCount {
		t.Fatalf("test execution did not use exact leakage-safe range: execution=%+v input=%+v partition=%+v",
			execution, input.Range, testPartition)
	}
	if input.Dataset.Fingerprint != plan.DatasetFingerprint ||
		input.Dataset.SourceRange == nil || *input.Dataset.SourceRange != plan.BaseInput.Range {
		t.Fatal("test input changed dataset identity or immutable source range")
	}
	selectedOrdinal := -1
	for _, trial := range plan.Trials {
		if trial.ID == artifact.Selection.SelectedTrialID {
			selectedOrdinal = trial.Ordinal
			if string(input.Strategy.Parameters) != string(trial.Parameters) {
				t.Fatal("test input does not preserve exact selected normalized parameters")
			}
		}
	}
	if selectedOrdinal < 0 {
		t.Fatal("selected trial was not found in plan")
	}
	if execution.ID == "" || execution.InputFingerprint == "" {
		t.Fatalf("test execution identity is incomplete: %+v", execution)
	}
	if testPartition.UsableRange.Start.Before(split.Partitions[1].UsableRange.End) {
		t.Fatal("test usable range overlaps validation usable range")
	}
}

func TestBuildTestPartitionExecutionRejectsNoSelectionAndTamperedArtifact(t *testing.T) {
	plan, split, policy, candidates := selectionFixture(t)
	policy.MinValidationSamples = 1000
	noSelection, err := BuildSelectionArtifact(plan, split, policy, candidates)
	if err != nil {
		t.Fatalf("build no-selection artifact: %v", err)
	}
	if noSelection.Selection.SelectedTrialID != "" {
		t.Fatal("fixture unexpectedly selected a candidate")
	}
	if _, _, err := BuildTestPartitionExecution(plan, noSelection); err == nil {
		t.Fatal("no-selection artifact authorized final test")
	}

	plan, split, policy, candidates = selectionFixture(t)
	artifact, err := BuildSelectionArtifact(plan, split, policy, candidates)
	if err != nil {
		t.Fatal(err)
	}
	artifact.Selection.SelectedTrialID = "foreign-trial"
	if _, _, err := BuildTestPartitionExecution(plan, artifact); err == nil {
		t.Fatal("tampered selection artifact authorized final test")
	}
}

func TestBuildTestPartitionExecutionRejectsForeignPlanAndMalformedSelectedEvidence(t *testing.T) {
	plan, split, policy, candidates := selectionFixture(t)
	artifact, err := BuildSelectionArtifact(plan, split, policy, candidates)
	if err != nil {
		t.Fatal(err)
	}
	foreign := plan
	foreign.Fingerprint = strings.Repeat("f", 64)
	if _, _, err := BuildTestPartitionExecution(foreign, artifact); err == nil {
		t.Fatal("selection artifact for another plan was accepted")
	}

	artifact.Candidates[0].Train = nil
	if _, _, err := BuildTestPartitionExecution(plan, artifact); err == nil {
		t.Fatal("selected candidate with missing train evidence was accepted")
	}
}

func TestBuildTestPartitionExecutionIdentityChangesWithFrozenArtifact(t *testing.T) {
	plan, split, policy, candidates := selectionFixture(t)
	firstArtifact, err := BuildSelectionArtifact(plan, split, policy, candidates)
	if err != nil {
		t.Fatal(err)
	}
	first, _, err := BuildTestPartitionExecution(plan, firstArtifact)
	if err != nil {
		t.Fatal(err)
	}

	policy.Version++
	secondArtifact, err := BuildSelectionArtifact(plan, split, policy, candidates)
	if err != nil {
		t.Fatal(err)
	}
	second, _, err := BuildTestPartitionExecution(plan, secondArtifact)
	if err != nil {
		t.Fatal(err)
	}
	if firstArtifact.Fingerprint == secondArtifact.Fingerprint || first.ID == second.ID ||
		first.SelectionArtifactFingerprint == second.SelectionArtifactFingerprint {
		t.Fatal("changed frozen selection artifact reused the prior final-test identity")
	}
}
