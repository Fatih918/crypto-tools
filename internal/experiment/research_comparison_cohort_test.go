package experiment

import (
	"strings"
	"testing"

	"github.com/Fatih918/crypto-tools/internal/backtest"
)

func validResearchComparisonIdentity() ResearchComparisonIdentity {
	return ResearchComparisonIdentity{
		Strategy:                  backtest.StrategyIdentity{ID: "cip.reference@1", Version: 1},
		ImplementationID:          "reference-impl-v1",
		DatasetFingerprint:        strings.Repeat("a", 64),
		ScopeFingerprint:          strings.Repeat("b", 64),
		UniversePolicyFingerprint: strings.Repeat("c", 64),
		ExecutionFingerprint:      strings.Repeat("d", 64),
		CostFingerprint:           strings.Repeat("e", 64),
		PortfolioFingerprint:      strings.Repeat("f", 64),
		EngineVersion:             backtest.BacktestEngineVersionV1,
		MetricPolicy:              backtest.DefaultPerformancePolicy(),
	}
}

func validResearchComparisonSources() []ResearchComparisonSource {
	identityFingerprint, _ := validResearchComparisonIdentity().Fingerprint()
	return []ResearchComparisonSource{
		{SourceID: "run-b", IdentityFingerprint: identityFingerprint, InputFingerprint: strings.Repeat("1", 64), ResultFingerprint: strings.Repeat("2", 64), EvidenceFingerprint: strings.Repeat("3", 64)},
		{SourceID: "run-a", IdentityFingerprint: identityFingerprint, InputFingerprint: strings.Repeat("4", 64), ResultFingerprint: strings.Repeat("5", 64), EvidenceFingerprint: strings.Repeat("6", 64)},
	}
}

func TestBuildResearchComparisonCohortIsDeterministicAndOrdered(t *testing.T) {
	identity := validResearchComparisonIdentity()
	sources := validResearchComparisonSources()
	first, err := BuildResearchComparisonCohort(identity, sources)
	if err != nil {
		t.Fatal(err)
	}
	second, err := BuildResearchComparisonCohort(identity, []ResearchComparisonSource{sources[1], sources[0]})
	if err != nil {
		t.Fatal(err)
	}
	if first.Fingerprint != second.Fingerprint {
		t.Fatalf("cohort fingerprints differ: %s != %s", first.Fingerprint, second.Fingerprint)
	}
	if first.Sources[0].SourceID != "run-a" || first.Sources[1].SourceID != "run-b" {
		t.Fatalf("sources are not canonically ordered: %+v", first.Sources)
	}
	if first.SchemaVersion != ResearchComparisonCohortSchemaVersion || len(first.Fingerprint) != 64 {
		t.Fatalf("invalid cohort envelope: %+v", first)
	}
}

func TestBuildResearchComparisonCohortRejectsInsufficientOrInvalidSources(t *testing.T) {
	identity := validResearchComparisonIdentity()
	tests := []struct {
		name    string
		sources []ResearchComparisonSource
	}{
		{name: "single source", sources: validResearchComparisonSources()[:1]},
		{name: "duplicate source", sources: []ResearchComparisonSource{
			validResearchComparisonSources()[0], validResearchComparisonSources()[0],
		}},
		{name: "missing evidence", sources: []ResearchComparisonSource{
			{SourceID: "run-a", IdentityFingerprint: func() string { value, _ := identity.Fingerprint(); return value }(), InputFingerprint: strings.Repeat("1", 64), ResultFingerprint: strings.Repeat("2", 64), EvidenceFingerprint: ""},
			validResearchComparisonSources()[1],
		}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if _, err := BuildResearchComparisonCohort(identity, test.sources); err == nil {
				t.Fatal("invalid cohort was accepted")
			}
		})
	}
}

func TestResearchComparisonIdentityRejectsIncompatibleIdentityInputs(t *testing.T) {
	identity := validResearchComparisonIdentity()
	identity.CostFingerprint = "not-a-digest"
	if _, err := identity.Fingerprint(); err == nil {
		t.Fatal("invalid cost identity was accepted")
	}
}

func TestBuildResearchComparisonCohortRejectsForeignSourceIdentity(t *testing.T) {
	sources := validResearchComparisonSources()
	sources[0].IdentityFingerprint = strings.Repeat("9", 64)
	if _, err := BuildResearchComparisonCohort(validResearchComparisonIdentity(), sources); err == nil {
		t.Fatal("source with a foreign compatibility identity was accepted")
	}
}
