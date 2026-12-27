package experiment

import (
	"reflect"
	"testing"
)

func TestBuildResearchComparisonReportArtifactIsDeterministic(t *testing.T) {
	identity, cohort, sources := comparisonMetricsFixture(t)
	first, err := BuildResearchComparisonReportArtifact(identity, cohort, sources)
	if err != nil {
		t.Fatal(err)
	}
	reversed := []ResearchComparisonMetricsSource{sources[1], sources[0]}
	second, err := BuildResearchComparisonReportArtifact(identity, cohort, reversed)
	if err != nil {
		t.Fatal(err)
	}
	if first.Fingerprint != second.Fingerprint {
		t.Fatalf("artifact fingerprint changed with input order: %s != %s", first.Fingerprint, second.Fingerprint)
	}
	if !reflect.DeepEqual(first, second) {
		t.Fatal("canonical artifacts differ for the same source set")
	}
	if err := first.Validate(); err != nil {
		t.Fatalf("valid artifact rejected: %v", err)
	}
}

func TestResearchComparisonReportArtifactRejectsTamperedDerivedReport(t *testing.T) {
	identity, cohort, sources := comparisonMetricsFixture(t)
	artifact, err := BuildResearchComparisonReportArtifact(identity, cohort, sources)
	if err != nil {
		t.Fatal(err)
	}
	artifact.Report.Series[0].Summary.Mean = "999"
	if err := artifact.Validate(); err == nil {
		t.Fatal("artifact with a tampered derived metric was accepted")
	}
}

func TestResearchComparisonReportArtifactRejectsTamperedSourceEvidence(t *testing.T) {
	identity, cohort, sources := comparisonMetricsFixture(t)
	artifact, err := BuildResearchComparisonReportArtifact(identity, cohort, sources)
	if err != nil {
		t.Fatal(err)
	}
	artifact.Sources[0].Source.EvidenceFingerprint = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	if err := artifact.Validate(); err == nil {
		t.Fatal("artifact with a foreign evidence fingerprint was accepted")
	}
}

func TestResearchComparisonReportArtifactRejectsNonCanonicalSourceOrder(t *testing.T) {
	identity, cohort, sources := comparisonMetricsFixture(t)
	artifact, err := BuildResearchComparisonReportArtifact(identity, cohort, sources)
	if err != nil {
		t.Fatal(err)
	}
	artifact.Sources[0], artifact.Sources[1] = artifact.Sources[1], artifact.Sources[0]
	artifact.Fingerprint, err = artifact.calculateFingerprint()
	if err != nil {
		t.Fatal(err)
	}
	if err := artifact.Validate(); err == nil {
		t.Fatal("artifact with non-canonical source order was accepted")
	}
}
