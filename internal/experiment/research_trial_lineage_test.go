package experiment

import (
	"strings"
	"testing"

	"github.com/Fatih918/crypto-tools/internal/backtest"
)

func TestBuildMultipleTestingEvidenceBindsPersistedSelectionAndMissingFamilies(t *testing.T) {
	protocol := validValidationProtocol(t)
	selectionFingerprint := strings.Repeat("a", 64)
	sensitivityInventory := strings.Repeat("b", 64)
	walkForwardInventory := strings.Repeat("c", 64)
	artifact := SelectionArtifact{
		Fingerprint:        selectionFingerprint,
		PlanFingerprint:    strings.Repeat("d", 64),
		DatasetFingerprint: protocol.BaseInput.Dataset.Fingerprint,
		Policy:             SelectionPolicy{PrimaryMetric: SelectionMetric("net_return")},
		Candidates: []SelectionCandidateReference{
			{TrialID: "trial-1", Status: TrialSucceeded},
			{TrialID: "trial-2", Status: TrialFailed},
			{TrialID: "trial-3", Status: TrialCancelled},
		},
	}
	evidence, err := BuildMultipleTestingEvidence("experiment-1", protocol, &artifact,
		[]string{"parameter_interactions"},
		map[string]string{
			"base_experiment_trials":          selectionFingerprint,
			"parameter_sensitivity_inventory": sensitivityInventory,
			"walk_forward_inventory":          walkForwardInventory,
		})
	if err != nil {
		t.Fatalf("BuildMultipleTestingEvidence() error = %v", err)
	}
	if evidence.TrialsConsidered != 3 || evidence.SuccessfulTrials != 1 || evidence.FailedTrials != 2 {
		t.Fatalf("unexpected trial accounting: %+v", evidence)
	}
	if evidence.SelectionMetric != "net_return" || evidence.TrialLedgerFingerprint == "" {
		t.Fatalf("missing selection metric or ledger fingerprint: %+v", evidence)
	}
	if !evidence.FinalTestUntouched || evidence.SelectionWindow != protocol.Development.Range ||
		evidence.EvaluationWindow != protocol.Validation.Range || evidence.FinalTestWindow != protocol.FinalTest.Range {
		t.Fatalf("evidence windows differ from immutable protocol: %+v", evidence)
	}
	if len(evidence.MissingSourceFamilies) != 1 || evidence.MissingSourceFamilies[0] != "parameter_interactions" {
		t.Fatalf("missing source families not preserved: %+v", evidence.MissingSourceFamilies)
	}
	if len(evidence.SourceFamilyFingerprints) != 3 || len(evidence.SourceFamilies) != 3 {
		t.Fatalf("source family inventory not preserved: %+v", evidence)
	}
}

func TestBuildMultipleTestingEvidenceRejectsUnknownOrDuplicateFamilies(t *testing.T) {
	protocol := validValidationProtocol(t)
	artifact := SelectionArtifact{
		Fingerprint: strings.Repeat("a", 64), PlanFingerprint: strings.Repeat("d", 64),
		DatasetFingerprint: protocol.BaseInput.Dataset.Fingerprint,
		Policy:             SelectionPolicy{PrimaryMetric: SelectionMetric("net_return")},
		Candidates:         []SelectionCandidateReference{{TrialID: "trial-1", Status: TrialSucceeded}},
	}
	sources := map[string]string{"base_experiment_trials": strings.Repeat("a", 64)}
	for _, missing := range [][]string{{"unknown-family"}, {"parameter_interactions", "parameter_interactions"}} {
		if _, err := BuildMultipleTestingEvidence("experiment-1", protocol, &artifact, missing, sources); err == nil {
			t.Fatalf("BuildMultipleTestingEvidence() accepted invalid missing families %v", missing)
		}
	}
	if _, err := BuildMultipleTestingEvidence("experiment-1", protocol, &artifact, nil,
		map[string]string{"base_experiment_trials": "not-a-digest"}); err == nil {
		t.Fatal("BuildMultipleTestingEvidence() accepted an invalid source-family fingerprint")
	}
}

func TestCheckMultipleTestingFailsClosedWhenResearchFamilyIsMissing(t *testing.T) {
	evidence := MultipleTestingEvidence{
		TrialsConsidered: 2, SuccessfulTrials: 1, FailedTrials: 1,
		SelectionMetric: "net_return", TrialLedgerFingerprint: strings.Repeat("a", 64),
		SourceFamilies:           []string{"base_experiment_trials"},
		SourceFamilyFingerprints: map[string]string{"base_experiment_trials": strings.Repeat("b", 64)},
		MissingSourceFamilies:    []string{"parameter_interactions"},
	}
	check := checkMultipleTesting(backtest.BacktestRunManifest{}, evidence, DefaultBiasRobustnessPolicy())
	if check.Status != "incomplete" {
		t.Fatalf("checkMultipleTesting() status = %q, want incomplete (%s)", check.Status, check.Reason)
	}
}

func TestBuildMultipleTestingEvidenceKeepsMissingBaseFamilyIncomplete(t *testing.T) {
	protocol := validValidationProtocol(t)
	evidence, err := BuildMultipleTestingEvidence("experiment-1", protocol, nil,
		[]string{"parameter_interactions"},
		map[string]string{
			"parameter_sensitivity_inventory": strings.Repeat("b", 64),
			"walk_forward_inventory":          strings.Repeat("c", 64),
		})
	if err != nil {
		t.Fatalf("BuildMultipleTestingEvidence() error = %v", err)
	}
	if evidence.TrialsConsidered != 0 || evidence.SelectionMetric != "" {
		t.Fatalf("missing base artifact must not fabricate trial counts: %+v", evidence)
	}
	if len(evidence.MissingSourceFamilies) != 2 ||
		evidence.MissingSourceFamilies[0] != "base_experiment_trials" ||
		evidence.MissingSourceFamilies[1] != "parameter_interactions" {
		t.Fatalf("missing source families not explicit: %+v", evidence.MissingSourceFamilies)
	}
	check := checkMultipleTesting(backtest.BacktestRunManifest{}, evidence, DefaultBiasRobustnessPolicy())
	if check.Status != "incomplete" {
		t.Fatalf("checkMultipleTesting() status = %q, want incomplete", check.Status)
	}
}
