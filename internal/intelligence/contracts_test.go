package intelligence

import (
	"testing"
	"time"
)

func validAssessment() Assessment {
	now := time.Date(2026, 12, 6, 6, 0, 0, 0, time.UTC)
	return Assessment{
		ID:          "assessment-1",
		AssetID:     "asset-1",
		Status:      AssessmentComplete,
		GeneratedAt: now,
		Evidence: []Evidence{{
			ID:         "evidence-1",
			Category:   "liquidity",
			Metric:     "quote_volume_24h",
			Status:     EvidenceObserved,
			Value:      "1250000.00",
			Unit:       "USDT",
			Source:     "example-provider",
			Reference:  "snapshot-123",
			ObservedAt: now,
		}},
		Findings: []Finding{{
			ID:          "finding-1",
			Category:    "liquidity",
			Status:      FindingSupported,
			Severity:    SeverityLow,
			Title:       "Observed liquidity",
			Summary:     "A source-reported quote volume is available.",
			EvidenceIDs: []string{"evidence-1"},
		}},
	}
}

func TestAssessmentValidateAcceptsLinkedEvidence(t *testing.T) {
	if err := validAssessment().Validate(); err != nil {
		t.Fatalf("Validate() error = %v", err)
	}
}

func TestAssessmentValidateRejectsUnknownEvidenceReference(t *testing.T) {
	assessment := validAssessment()
	assessment.Findings[0].EvidenceIDs = []string{"missing-evidence"}

	if err := assessment.Validate(); err == nil {
		t.Fatal("Validate() error = nil, want unknown evidence reference")
	}
}

func TestAssessmentValidateRejectsDuplicateEvidenceIDs(t *testing.T) {
	assessment := validAssessment()
	assessment.Evidence = append(assessment.Evidence, assessment.Evidence[0])

	if err := assessment.Validate(); err == nil {
		t.Fatal("Validate() error = nil, want duplicate evidence id")
	}
}

func TestObservedEvidenceRequiresSourceAndTimestamp(t *testing.T) {
	evidence := validAssessment().Evidence[0]
	evidence.Source = ""
	if err := evidence.Validate(); err == nil {
		t.Fatal("Validate() error = nil, want missing source")
	}

	evidence = validAssessment().Evidence[0]
	evidence.ObservedAt = time.Time{}
	if err := evidence.Validate(); err == nil {
		t.Fatal("Validate() error = nil, want missing observed_at")
	}
}

func TestInsufficientDataCannotClaimSeverity(t *testing.T) {
	finding := Finding{
		ID:       "finding-1",
		Category: "contract",
		Status:   FindingInsufficientData,
		Severity: SeverityHigh,
		Title:    "Contract risk unavailable",
		Summary:  "No supported contract evidence is available.",
	}
	if err := finding.Validate(); err == nil {
		t.Fatal("Validate() error = nil, want unknown severity requirement")
	}
}

func TestInsufficientDataFindingAllowsUnknownSeverity(t *testing.T) {
	finding := Finding{
		ID:       "finding-1",
		Category: "contract",
		Status:   FindingInsufficientData,
		Severity: SeverityUnknown,
		Title:    "Contract risk unavailable",
		Summary:  "No supported contract evidence is available.",
	}
	if err := finding.Validate(); err != nil {
		t.Fatalf("Validate() error = %v", err)
	}
}
