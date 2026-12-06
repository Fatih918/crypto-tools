package intelligence

import (
	"errors"
	"testing"
)

func TestMapLiquiditySourceToRiskAssessmentsMapsSupportedSource(t *testing.T) {
	window := mappingTestWindow()
	source := SourceDescriptor{
		ID: window.Provenance.SourceID, Name: "Market data source",
		Capabilities: []SourceCapability{CapabilityMarketLiquidity},
	}
	result, err := MapLiquiditySourceToRiskAssessments(
		source,
		CapabilityDeclaration{Capability: CapabilityMarketLiquidity, Status: CapabilitySupported},
		&window,
		mappingFreshnessPolicy(window),
		"supported-source",
		LiquidityMetricSeverityPolicy{QuoteTurnover: SeverityLow, TradeCount: SeverityMedium},
	)
	if err != nil {
		t.Fatalf("MapLiquiditySourceToRiskAssessments(): %v", err)
	}
	if len(result.Evidence) != 2 || result.Evidence[0].Status != EvidenceObserved ||
		result.Evidence[0].Source != source.ID {
		t.Fatalf("supported source mapping = %+v", result)
	}
}

func TestMapLiquiditySourceToRiskAssessmentsEmitsUnsupportedEvidence(t *testing.T) {
	source := SourceDescriptor{ID: "metadata-only", Name: "Metadata-only source"}
	result, err := MapLiquiditySourceToRiskAssessments(
		source,
		CapabilityDeclaration{
			Capability: CapabilityMarketLiquidity,
			Status: CapabilityUnsupported,
			Reason: "source does not publish venue activity metrics",
		},
		nil,
		LiquidityFreshnessPolicy{},
		"unsupported-source",
		LiquidityMetricSeverityPolicy{},
	)
	if err != nil {
		t.Fatalf("MapLiquiditySourceToRiskAssessments(): %v", err)
	}
	if len(result.Evidence) != 2 || len(result.MetricAssessments) != 2 {
		t.Fatalf("expected two unavailable metrics, got %+v", result)
	}
	for i, evidence := range result.Evidence {
		if evidence.Status != EvidenceUnsupported || evidence.Value != "" || evidence.Unit != "" ||
			evidence.Source != source.ID || evidence.Reason == "" {
			t.Fatalf("evidence %d is not explicitly unsupported: %+v", i, evidence)
		}
		metric := result.MetricAssessments[i]
		if metric.Status != EvidenceUnsupported || metric.Severity != SeverityUnknown ||
			len(metric.EvidenceIDs) != 1 || metric.EvidenceIDs[0] != evidence.ID {
			t.Fatalf("metric assessment %d is inconsistent: %+v", i, metric)
		}
	}
	if result.Freshness.Status != LiquidityFreshnessUnknown {
		t.Fatalf("unsupported source freshness = %q, want unknown", result.Freshness.Status)
	}
}

func TestMapLiquiditySourceToRiskAssessmentsRejectsCapabilityContradictions(t *testing.T) {
	window := mappingTestWindow()
	tests := []struct {
		name string
		source SourceDescriptor
		declaration CapabilityDeclaration
		window *LiquidityWindow
	}{
		{
			name: "supported declaration absent from descriptor",
			source: SourceDescriptor{ID: "source", Name: "Source"},
			declaration: CapabilityDeclaration{Capability: CapabilityMarketLiquidity, Status: CapabilitySupported},
			window: &window,
		},
		{
			name: "unsupported declaration conflicts with descriptor",
			source: SourceDescriptor{ID: window.Provenance.SourceID, Name: "Source", Capabilities: []SourceCapability{CapabilityMarketLiquidity}},
			declaration: CapabilityDeclaration{Capability: CapabilityMarketLiquidity, Status: CapabilityUnsupported, Reason: "not supported"},
		},
		{
			name: "unsupported source supplied data",
			source: SourceDescriptor{ID: "source", Name: "Source"},
			declaration: CapabilityDeclaration{Capability: CapabilityMarketLiquidity, Status: CapabilityUnsupported, Reason: "not supported"},
			window: &window,
		},
		{
			name: "supported source missing data window",
			source: SourceDescriptor{ID: window.Provenance.SourceID, Name: "Source", Capabilities: []SourceCapability{CapabilityMarketLiquidity}},
			declaration: CapabilityDeclaration{Capability: CapabilityMarketLiquidity, Status: CapabilitySupported},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := MapLiquiditySourceToRiskAssessments(
				test.source, test.declaration, test.window, mappingFreshnessPolicy(window),
				"invalid-source", LiquidityMetricSeverityPolicy{QuoteTurnover: SeverityLow, TradeCount: SeverityLow},
			)
			if !errors.Is(err, ErrInvalidLiquidityCapabilityMapping) {
				t.Fatalf("error = %v, want ErrInvalidLiquidityCapabilityMapping", err)
			}
		})
	}
}

func TestMapLiquiditySourceToRiskAssessmentsRejectsProvenanceMismatch(t *testing.T) {
	window := mappingTestWindow()
	source := SourceDescriptor{
		ID: "different-source", Name: "Different source",
		Capabilities: []SourceCapability{CapabilityMarketLiquidity},
	}
	_, err := MapLiquiditySourceToRiskAssessments(
		source,
		CapabilityDeclaration{Capability: CapabilityMarketLiquidity, Status: CapabilitySupported},
		&window,
		mappingFreshnessPolicy(window),
		"mismatched-source",
		LiquidityMetricSeverityPolicy{QuoteTurnover: SeverityLow, TradeCount: SeverityLow},
	)
	if !errors.Is(err, ErrInvalidLiquidityCapabilityMapping) {
		t.Fatalf("error = %v, want ErrInvalidLiquidityCapabilityMapping", err)
	}
}

func TestMapLiquiditySourceToRiskAssessmentsRejectsInvalidDeclaration(t *testing.T) {
	source := SourceDescriptor{ID: "source", Name: "Source"}
	_, err := MapLiquiditySourceToRiskAssessments(
		source,
		CapabilityDeclaration{Capability: CapabilityMarketLiquidity, Status: CapabilityUnsupported},
		nil, LiquidityFreshnessPolicy{}, "invalid-declaration", LiquidityMetricSeverityPolicy{},
	)
	if !errors.Is(err, ErrInvalidLiquidityCapabilityMapping) {
		t.Fatalf("error = %v, want ErrInvalidLiquidityCapabilityMapping", err)
	}
}
