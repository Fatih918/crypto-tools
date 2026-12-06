package intelligence

import (
	"errors"
	"fmt"
	"strings"
)

var ErrInvalidAssessmentPolicy = errors.New("invalid risk assessment policy")

type RiskDimension string

const (
	DimensionContract   RiskDimension = "contract"
	DimensionLiquidity  RiskDimension = "liquidity"
	DimensionTokenomics RiskDimension = "tokenomics"
)

type UnavailableEvidenceAction string

const (
	UnavailableExcludeFromDimensionScore UnavailableEvidenceAction = "exclude_from_dimension_score"
	UnavailableInvalidateDimension       UnavailableEvidenceAction = "invalidate_dimension"
)

// SeverityPoints maps qualitative finding severities to policy-defined
// basis-point risk values. These are policy inputs, not calibrated
// probabilities or claims about expected loss.
type SeverityPoints struct {
	Informational int
	Low           int
	Medium        int
	High          int
	Critical      int
}

// UnavailableEvidencePolicy makes the effect of each unavailable state
// explicit. No unavailable state can be configured as a numeric zero.
type UnavailableEvidencePolicy struct {
	Missing     UnavailableEvidenceAction
	Stale       UnavailableEvidenceAction
	Unsupported UnavailableEvidenceAction
	Conflicted  UnavailableEvidenceAction
}

// RiskDimensionPolicy declares the metrics required to assess one dimension,
// its contribution to the overall policy, and its minimum evidence coverage.
type RiskDimensionPolicy struct {
	Dimension          RiskDimension
	WeightBPS          int
	RequiredMetrics    []string
	MinimumCoverageBPS int
}

// RiskAssessmentPolicy is a versioned, caller-supplied policy contract.
// Evaluation and persistence are deliberately separate from this schema.
type RiskAssessmentPolicy struct {
	Version                   string
	Dimensions                []RiskDimensionPolicy
	MinimumOverallCoverageBPS int
	SeverityPoints            SeverityPoints
	UnavailableEvidence       UnavailableEvidencePolicy
}

func (p RiskAssessmentPolicy) Validate() error {
	if strings.TrimSpace(p.Version) == "" {
		return fmt.Errorf("%w: policy version is required", ErrInvalidAssessmentPolicy)
	}
	if len(p.Dimensions) == 0 {
		return fmt.Errorf("%w: at least one dimension is required", ErrInvalidAssessmentPolicy)
	}
	if !validBasisPoints(p.MinimumOverallCoverageBPS, false) {
		return fmt.Errorf("%w: minimum overall coverage must be between 1 and 10000 basis points", ErrInvalidAssessmentPolicy)
	}
	if err := p.SeverityPoints.validate(); err != nil {
		return err
	}
	if err := p.UnavailableEvidence.validate(); err != nil {
		return err
	}

	seenDimensions := make(map[RiskDimension]struct{}, len(p.Dimensions))
	totalWeight := 0
	for _, dimension := range p.Dimensions {
		if !knownRiskDimension(dimension.Dimension) {
			return fmt.Errorf("%w: unknown risk dimension %q", ErrInvalidAssessmentPolicy, dimension.Dimension)
		}
		if _, exists := seenDimensions[dimension.Dimension]; exists {
			return fmt.Errorf("%w: duplicate risk dimension %q", ErrInvalidAssessmentPolicy, dimension.Dimension)
		}
		seenDimensions[dimension.Dimension] = struct{}{}
		if !validBasisPoints(dimension.WeightBPS, false) {
			return fmt.Errorf("%w: dimension %q weight must be between 1 and 10000 basis points", ErrInvalidAssessmentPolicy, dimension.Dimension)
		}
		if !validBasisPoints(dimension.MinimumCoverageBPS, false) {
			return fmt.Errorf("%w: dimension %q minimum coverage must be between 1 and 10000 basis points", ErrInvalidAssessmentPolicy, dimension.Dimension)
		}
		if len(dimension.RequiredMetrics) == 0 {
			return fmt.Errorf("%w: dimension %q requires at least one metric", ErrInvalidAssessmentPolicy, dimension.Dimension)
		}
		seenMetrics := make(map[string]struct{}, len(dimension.RequiredMetrics))
		for _, metric := range dimension.RequiredMetrics {
			if strings.TrimSpace(metric) == "" || metric != strings.TrimSpace(metric) {
				return fmt.Errorf("%w: dimension %q contains an empty or non-canonical metric", ErrInvalidAssessmentPolicy, dimension.Dimension)
			}
			if _, exists := seenMetrics[metric]; exists {
				return fmt.Errorf("%w: dimension %q contains duplicate metric %q", ErrInvalidAssessmentPolicy, dimension.Dimension, metric)
			}
			seenMetrics[metric] = struct{}{}
		}
		totalWeight += dimension.WeightBPS
	}
	if totalWeight != 10000 {
		return fmt.Errorf("%w: dimension weights must total 10000 basis points, got %d", ErrInvalidAssessmentPolicy, totalWeight)
	}
	return nil
}

func (p SeverityPoints) validate() error {
	values := []int{p.Informational, p.Low, p.Medium, p.High, p.Critical}
	for _, value := range values {
		if !validBasisPoints(value, true) {
			return fmt.Errorf("%w: severity points must be between 0 and 10000 basis points", ErrInvalidAssessmentPolicy)
		}
	}
	for i := 1; i < len(values); i++ {
		if values[i] < values[i-1] {
			return fmt.Errorf("%w: severity points must be monotonically non-decreasing", ErrInvalidAssessmentPolicy)
		}
	}
	return nil
}

func (p UnavailableEvidencePolicy) validate() error {
	actions := []UnavailableEvidenceAction{p.Missing, p.Stale, p.Unsupported, p.Conflicted}
	for _, action := range actions {
		switch action {
		case UnavailableExcludeFromDimensionScore, UnavailableInvalidateDimension:
		default:
			return fmt.Errorf("%w: every unavailable evidence status requires an explicit supported action", ErrInvalidAssessmentPolicy)
		}
	}
	return nil
}

func validBasisPoints(value int, allowZero bool) bool {
	if allowZero {
		return value >= 0 && value <= 10000
	}
	return value >= 1 && value <= 10000
}

func knownRiskDimension(dimension RiskDimension) bool {
	switch dimension {
	case DimensionContract, DimensionLiquidity, DimensionTokenomics:
		return true
	default:
		return false
	}
}
