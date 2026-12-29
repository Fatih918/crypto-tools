package experiment

import (
	"strings"
	"testing"
	"time"

	"github.com/Fatih918/crypto-tools/internal/backtest"
)

func sensitivityCandidateSampleEvidenceFixture(t *testing.T) (ParameterSensitivityPlan, SensitivityCandidateExecutionManifest, LeakageSafeSplit, backtest.PortfolioSimulationResult) {
	t.Helper()
	parent, artifact, definition := parameterSensitivityFixture(t)
	sensitivity, err := BuildParameterSensitivityPlan(parent, artifact, definition, []ParameterSensitivityDimension{{Name: "threshold", Step: "0.25"}})
	if err != nil {
		t.Fatalf("build sensitivity plan: %v", err)
	}
	manifest, err := BuildSensitivityCandidateExecutionManifest(sensitivity, parent, 0)
	if err != nil {
		t.Fatalf("build candidate manifest: %v", err)
	}
	split := artifact.LeakageSafeSplit
	var validation *LeakageSafePartition
	for i := range split.Partitions {
		if split.Partitions[i].Name == PartitionValidation {
			validation = &split.Partitions[i]
			break
		}
	}
	if validation == nil {
		t.Fatal("validation partition missing")
	}
	available := validation.UsableRange.Start.Add(2 * time.Hour)
	trade := partitionEvidenceTradeFixture("sensitivity-candidate", available, available.Add(time.Hour), available.Add(2*time.Hour))
	simulation := partitionEvidenceSimulationFixture(split.DatasetFingerprint, trade)
	return sensitivity, manifest, split, simulation
}

func TestBuildSensitivityCandidateSampleEvidenceBindsCandidateM13Result(t *testing.T) {
	sensitivity, manifest, split, simulation := sensitivityCandidateSampleEvidenceFixture(t)
	resultFingerprint := strings.Repeat("c", 64)
	artifact, err := BuildSensitivityCandidateSampleEvidence("experiment-001", sensitivity, manifest, split, simulation, resultFingerprint)
	if err != nil {
		t.Fatalf("build candidate sample evidence: %v", err)
	}
	if artifact.SensitivityFingerprint != sensitivity.Fingerprint ||
		artifact.CandidateID != manifest.CandidateID || artifact.ExecutionID != manifest.ExecutionID ||
		artifact.RunID != simulation.RunID || artifact.InputFingerprint != manifest.InputFingerprint ||
		artifact.ResultFingerprint != resultFingerprint || artifact.DatasetFingerprint != split.DatasetFingerprint ||
		artifact.LeakageSafeSplitFingerprint != split.Fingerprint {
		t.Fatalf("candidate evidence is not bound to exact source identities: %+v", artifact)
	}
	if len(artifact.Windows) != 1 || artifact.Windows[0].Partition != PartitionValidation ||
		len(artifact.Validation.Accepted) != 1 || len(artifact.Validation.Rejected) != 0 {
		t.Fatalf("unexpected validation evidence: %+v", artifact)
	}
	if !validSHA256Fingerprint(artifact.Fingerprint) {
		t.Fatalf("invalid candidate sample evidence fingerprint %q", artifact.Fingerprint)
	}
	if err := ValidateSensitivityCandidateSampleEvidence(artifact, sensitivity, manifest, split, simulation); err != nil {
		t.Fatalf("validate reconstructed candidate evidence: %v", err)
	}
}

func TestBuildSensitivityCandidateSampleEvidenceRejectsForeignPartitionAndMismatchedSources(t *testing.T) {
	sensitivity, manifest, split, simulation := sensitivityCandidateSampleEvidenceFixture(t)
	foreignRange := split.Partitions[0].UsableRange
	available := foreignRange.Start.Add(2 * time.Hour)
	foreign := partitionEvidenceSimulationFixture(split.DatasetFingerprint,
		partitionEvidenceTradeFixture("foreign-candidate", available, available.Add(time.Hour), available.Add(2*time.Hour)))
	tests := []struct {
		name              string
		sensitivity       ParameterSensitivityPlan
		manifest          SensitivityCandidateExecutionManifest
		split             LeakageSafeSplit
		simulation        backtest.PortfolioSimulationResult
		resultFingerprint string
	}{
		{name: "foreign partition trade", sensitivity: sensitivity, manifest: manifest, split: split, simulation: foreign, resultFingerprint: strings.Repeat("c", 64)},
		{name: "manifest sensitivity mismatch", sensitivity: sensitivity, manifest: func() SensitivityCandidateExecutionManifest {
			v := manifest
			v.SensitivityFingerprint = strings.Repeat("d", 64)
			return v
		}(), split: split, simulation: simulation, resultFingerprint: strings.Repeat("c", 64)},
		{name: "manifest input mismatch", sensitivity: sensitivity, manifest: func() SensitivityCandidateExecutionManifest {
			v := manifest
			v.InputFingerprint = strings.Repeat("d", 64)
			return v
		}(), split: split, simulation: simulation, resultFingerprint: strings.Repeat("c", 64)},
		{name: "invalid result fingerprint", sensitivity: sensitivity, manifest: manifest, split: split, simulation: simulation, resultFingerprint: "not-a-digest"},
		{name: "dataset mismatch", sensitivity: sensitivity, manifest: manifest, split: func() LeakageSafeSplit { v := split; v.DatasetFingerprint = strings.Repeat("d", 64); return v }(), simulation: simulation, resultFingerprint: strings.Repeat("c", 64)},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if _, err := BuildSensitivityCandidateSampleEvidence("experiment-001", test.sensitivity, test.manifest, test.split, test.simulation, test.resultFingerprint); err == nil {
				t.Fatal("expected fail-closed error")
			}
		})
	}
}

func TestValidateSensitivityCandidateSampleEvidenceRejectsTampering(t *testing.T) {
	sensitivity, manifest, split, simulation := sensitivityCandidateSampleEvidenceFixture(t)
	artifact, err := BuildSensitivityCandidateSampleEvidence("experiment-001", sensitivity, manifest, split, simulation, strings.Repeat("c", 64))
	if err != nil {
		t.Fatalf("build candidate sample evidence: %v", err)
	}
	artifact.Validation.Accepted[0].OutcomeRange.End = artifact.Validation.Accepted[0].OutcomeRange.End.Add(time.Hour)
	if err := ValidateSensitivityCandidateSampleEvidence(artifact, sensitivity, manifest, split, simulation); err == nil {
		t.Fatal("tampered candidate sample evidence must be rejected")
	}
}
