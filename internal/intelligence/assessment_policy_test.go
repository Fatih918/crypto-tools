package intelligence

import (
	"errors"
	"strings"
	"testing"
)

func validRiskAssessmentPolicy() RiskAssessmentPolicy {
	return RiskAssessmentPolicy{
		Version: "cip-risk-v1",
		Dimensions: []RiskDimensionPolicy{
			{Dimension: DimensionContract, WeightBPS: 3000, RequiredMetrics: []string{"owner_controlled", "is_proxy"}, MinimumCoverageBPS: 5000},
			{Dimension: DimensionLiquidity, WeightBPS: 4000, RequiredMetrics: []string{"quote_turnover", "trade_count"}, MinimumCoverageBPS: 7500},
			{Dimension: DimensionTokenomics, WeightBPS: 3000, RequiredMetrics: []string{"circulating", "total", "max"}, MinimumCoverageBPS: 5000},
		},
		MinimumOverallCoverageBPS: 6000,
		SeverityPoints:            SeverityPoints{Informational: 0, Low: 2000, Medium: 5000, High: 7500, Critical: 10000},
		UnavailableEvidence: UnavailableEvidencePolicy{
			Missing:     UnavailableExcludeFromDimensionScore,
			Stale:       UnavailableInvalidateDimension,
			Unsupported: UnavailableInvalidateDimension,
			Conflicted:  UnavailableInvalidateDimension,
		},
	}
}

func TestRiskAssessmentPolicyValidate(t *testing.T) {
	if err := validRiskAssessmentPolicy().Validate(); err != nil {
		t.Fatalf("valid policy rejected: %v", err)
	}
}

func TestRiskAssessmentPolicyRejectsInvalidPolicy(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*RiskAssessmentPolicy)
		want   string
	}{
		{"missing version", func(p *RiskAssessmentPolicy) { p.Version = " " }, "version"},
		{"no dimensions", func(p *RiskAssessmentPolicy) { p.Dimensions = nil }, "at least one dimension"},
		{"overall coverage out of range", func(p *RiskAssessmentPolicy) { p.MinimumOverallCoverageBPS = 10001 }, "overall coverage"},
		{"weights do not sum to 10000", func(p *RiskAssessmentPolicy) { p.Dimensions[0].WeightBPS-- }, "weights must total"},
		{"duplicate dimension", func(p *RiskAssessmentPolicy) { p.Dimensions = append(p.Dimensions, p.Dimensions[0]) }, "duplicate risk dimension"},
		{"unknown dimension", func(p *RiskAssessmentPolicy) { p.Dimensions[0].Dimension = "social" }, "unknown risk dimension"},
		{"empty required metrics", func(p *RiskAssessmentPolicy) { p.Dimensions[0].RequiredMetrics = nil }, "requires at least one metric"},
		{"duplicate metric", func(p *RiskAssessmentPolicy) {
			p.Dimensions[0].RequiredMetrics = []string{"owner_controlled", "owner_controlled"}
		}, "duplicate metric"},
		{"noncanonical metric", func(p *RiskAssessmentPolicy) { p.Dimensions[0].RequiredMetrics[0] = " owner_controlled " }, "non-canonical metric"},
		{"coverage out of range", func(p *RiskAssessmentPolicy) { p.Dimensions[0].MinimumCoverageBPS = 0 }, "minimum coverage"},
		{"severity points out of range", func(p *RiskAssessmentPolicy) { p.SeverityPoints.Critical = 10001 }, "severity points"},
		{"severity points not monotonic", func(p *RiskAssessmentPolicy) { p.SeverityPoints.High = 4000 }, "monotonically"},
		{"missing evidence action", func(p *RiskAssessmentPolicy) { p.UnavailableEvidence.Stale = "" }, "explicit supported action"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			policy := validRiskAssessmentPolicy()
			tt.mutate(&policy)
			err := policy.Validate()
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("Validate() error = %v, want substring %q", err, tt.want)
			}
		})
	}
}

func TestUnavailableEvidencePolicyCannotAssignNumericZero(t *testing.T) {
	policy := validRiskAssessmentPolicy()
	// The contract accepts only explicit handling actions, never numeric
	// values or a "treat missing as zero" mode.
	policy.UnavailableEvidence.Missing = UnavailableEvidenceAction("zero")
	if err := policy.Validate(); err == nil {
		t.Fatal("expected unsupported unavailable-evidence action to be rejected")
	}
}

func TestRiskAssessmentPolicyValidationWrapsSentinel(t *testing.T) {
	policy := validRiskAssessmentPolicy()
	policy.Version = ""
	err := policy.Validate()
	if !errors.Is(err, ErrInvalidAssessmentPolicy) {
		t.Fatalf("Validate() error = %v, want ErrInvalidAssessmentPolicy", err)
	}
}
