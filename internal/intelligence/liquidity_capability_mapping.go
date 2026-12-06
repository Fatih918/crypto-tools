package intelligence

import (
	"errors"
	"fmt"
	"strings"
)

var ErrInvalidLiquidityCapabilityMapping = errors.New("invalid liquidity capability mapping")

// MapLiquiditySourceToRiskAssessments enforces an explicit source capability
// declaration before mapping venue liquidity observations. A source that
// declares the capability unsupported produces unavailable evidence; it never
// produces synthetic zero-valued observations.
func MapLiquiditySourceToRiskAssessments(
	source SourceDescriptor,
	declaration CapabilityDeclaration,
	window *LiquidityWindow,
	freshnessPolicy LiquidityFreshnessPolicy,
	evidenceIDPrefix string,
	severityPolicy LiquidityMetricSeverityPolicy,
) (LiquidityAssessmentMapping, error) {
	var empty LiquidityAssessmentMapping
	if err := source.Validate(); err != nil {
		return empty, fmt.Errorf("%w: source: %v", ErrInvalidLiquidityCapabilityMapping, err)
	}
	if err := declaration.Validate(); err != nil {
		return empty, fmt.Errorf("%w: declaration: %v", ErrInvalidLiquidityCapabilityMapping, err)
	}
	if declaration.Capability != CapabilityMarketLiquidity {
		return empty, fmt.Errorf("%w: declaration must target %q", ErrInvalidLiquidityCapabilityMapping, CapabilityMarketLiquidity)
	}
	if strings.TrimSpace(evidenceIDPrefix) == "" || evidenceIDPrefix != strings.TrimSpace(evidenceIDPrefix) {
		return empty, fmt.Errorf("%w: a canonical evidence ID prefix is required", ErrInvalidLiquidityCapabilityMapping)
	}

	declaredSupported := sourceDeclaresCapability(source, CapabilityMarketLiquidity)
	switch declaration.Status {
	case CapabilitySupported:
		if !declaredSupported {
			return empty, fmt.Errorf("%w: supported declaration is absent from source descriptor", ErrInvalidLiquidityCapabilityMapping)
		}
		if window == nil {
			return empty, fmt.Errorf("%w: supported source requires a liquidity window", ErrInvalidLiquidityCapabilityMapping)
		}
		if window.Provenance.SourceID != source.ID {
			return empty, fmt.Errorf("%w: window provenance source %q does not match descriptor %q", ErrInvalidLiquidityCapabilityMapping, window.Provenance.SourceID, source.ID)
		}
		return MapLiquidityWindowToRiskAssessments(*window, freshnessPolicy, evidenceIDPrefix, severityPolicy)
	case CapabilityUnsupported:
		if declaredSupported {
			return empty, fmt.Errorf("%w: unsupported declaration conflicts with source descriptor", ErrInvalidLiquidityCapabilityMapping)
		}
		if window != nil {
			return empty, fmt.Errorf("%w: unsupported source must not supply a liquidity window", ErrInvalidLiquidityCapabilityMapping)
		}
		return unsupportedLiquidityMapping(source, declaration, evidenceIDPrefix), nil
	default:
		return empty, fmt.Errorf("%w: unknown capability status %q", ErrInvalidLiquidityCapabilityMapping, declaration.Status)
	}
}

func sourceDeclaresCapability(source SourceDescriptor, capability SourceCapability) bool {
	for _, declared := range source.Capabilities {
		if declared == capability {
			return true
		}
	}
	return false
}

func unsupportedLiquidityMapping(source SourceDescriptor, declaration CapabilityDeclaration, idPrefix string) LiquidityAssessmentMapping {
	metrics := []string{LiquidityMetricQuoteTurnover, LiquidityMetricTradeCount}
	result := LiquidityAssessmentMapping{
		Freshness:         LiquidityFreshness{Status: LiquidityFreshnessUnknown},
		Evidence:          make([]Evidence, 0, len(metrics)),
		MetricAssessments: make([]MetricAssessment, 0, len(metrics)),
	}
	reason := "source_capability_unsupported: " + declaration.Reason
	for _, metric := range metrics {
		id := idPrefix + ":" + metric
		result.Evidence = append(result.Evidence, Evidence{
			ID: id, Category: string(DimensionLiquidity), Metric: metric,
			Status: EvidenceUnsupported, Source: source.ID, Reason: reason,
		})
		result.MetricAssessments = append(result.MetricAssessments, MetricAssessment{
			Dimension: DimensionLiquidity, Metric: metric,
			Status: EvidenceUnsupported, Severity: SeverityUnknown,
			EvidenceIDs: []string{id},
		})
	}
	return result
}
