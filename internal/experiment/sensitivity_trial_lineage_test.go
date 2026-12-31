package experiment

import (
	"strings"
	"testing"
)

func TestBuildSensitivityTrialLineageAccountsForUnresolvedCandidates(t *testing.T) {
	sensitivityFingerprint := strings.Repeat("a", 64)
	candidates := []SensitivityTrialCandidateEvidence{
		{CandidateID: "candidate-c", Outcome: SensitivityTrialUnresolved},
		{CandidateID: "candidate-a", Outcome: SensitivityTrialSuccessful, LifecycleFingerprint: strings.Repeat("b", 64), ResultFingerprint: strings.Repeat("c", 64)},
		{CandidateID: "candidate-b", Outcome: SensitivityTrialFailed, LifecycleFingerprint: strings.Repeat("d", 64)},
	}
	lineage, err := BuildSensitivityTrialLineage(sensitivityFingerprint, candidates)
	if err != nil {
		t.Fatal(err)
	}
	if lineage.TrialsConsidered != 3 || lineage.SuccessfulTrials != 1 || lineage.FailedTrials != 1 || lineage.UnresolvedTrials != 1 || lineage.Complete {
		t.Fatalf("unexpected sensitivity outcome accounting: %+v", lineage)
	}
	reordered, err := BuildSensitivityTrialLineage(sensitivityFingerprint, []SensitivityTrialCandidateEvidence{candidates[2], candidates[0], candidates[1]})
	if err != nil {
		t.Fatal(err)
	}
	if reordered.Fingerprint != lineage.Fingerprint {
		t.Fatalf("candidate ordering changed lineage fingerprint: %s != %s", reordered.Fingerprint, lineage.Fingerprint)
	}
}

func TestBuildSensitivityTrialLineageRequiresVerifiedSuccessfulEvidence(t *testing.T) {
	_, err := BuildSensitivityTrialLineage(strings.Repeat("a", 64), []SensitivityTrialCandidateEvidence{
		{CandidateID: "candidate-a", Outcome: SensitivityTrialSuccessful, LifecycleFingerprint: strings.Repeat("b", 64)},
	})
	if err == nil {
		t.Fatal("successful candidate without M13 result fingerprint was accepted")
	}
}

func TestBuildSensitivityTrialLineageRejectsInvalidAndDuplicateCandidates(t *testing.T) {
	valid := SensitivityTrialCandidateEvidence{CandidateID: "candidate-a", Outcome: SensitivityTrialUnresolved}
	for name, candidates := range map[string][]SensitivityTrialCandidateEvidence{
		"duplicate":          {valid, valid},
		"invalid outcome":    {{CandidateID: "candidate-a", Outcome: "pending"}},
		"failed with result": {{CandidateID: "candidate-a", Outcome: SensitivityTrialFailed, LifecycleFingerprint: strings.Repeat("b", 64), ResultFingerprint: strings.Repeat("c", 64)}},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := BuildSensitivityTrialLineage(strings.Repeat("a", 64), candidates); err == nil {
				t.Fatal("invalid candidate inventory was accepted")
			}
		})
	}
}
