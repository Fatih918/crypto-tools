package intelligence

import (
	"errors"
	"fmt"
	"sort"
	"time"
)

var ErrInvalidRiskEvaluation = errors.New("invalid risk evaluation input")

type MetricAssessment struct {
	Dimension   RiskDimension
	Metric      string
	Status      EvidenceStatus
	Severity    RiskSeverity
	EvidenceIDs []string
}

type DimensionAssessmentStatus string

const (
	DimensionAssessmentComplete     DimensionAssessmentStatus = "complete"
	DimensionAssessmentPartial      DimensionAssessmentStatus = "partial"
	DimensionAssessmentInsufficient DimensionAssessmentStatus = "insufficient_data"
)

type DimensionRiskResult struct {
	Dimension           RiskDimension
	WeightBPS           int
	MinimumCoverageBPS  int
	RequiredMetricCount int
	ObservedMetricCount int
	CoverageBPS         int
	Status              DimensionAssessmentStatus
	DecisionReason      string
	ScoreBPS            *int
	ExcludedMetrics     []string
	InvalidatedMetrics  []string
}

type EvidenceAuditReference struct {
	ID         string
	Status     EvidenceStatus
	Value      string
	Unit       string
	Source     string
	Reference  string
	ObservedAt time.Time
	Reason     string
}

type MetricAuditTrace struct {
	Dimension                   RiskDimension
	Metric                      string
	Status                      EvidenceStatus
	Severity                    RiskSeverity
	MappedSeverityPointsBPS     *int
	UnavailableAction           UnavailableEvidenceAction
	ContributesToDimensionScore bool
	DecisionReason              string
	Evidence                    []EvidenceAuditReference
}

type RiskEvaluation struct {
	Policy                   RiskAssessmentPolicy
	PolicyVersion            string
	OverallCoverageBPS       int
	MinimumCoverageBPS       int
	ScoredDimensionWeightBPS int
	Status                   AssessmentStatus
	OverallDecisionReason    string
	ScoreBPS                 *int
	Dimensions               []DimensionRiskResult
	MetricTraces             []MetricAuditTrace
}

// EvaluateRiskAssessment deterministically evaluates normalized, evidence-backed
// metric assessments. It never imputes unavailable evidence as a numeric score.
// Scores are policy-defined risk-index basis points, not probabilities.
func EvaluateRiskAssessment(policy RiskAssessmentPolicy, evidence []Evidence, metrics []MetricAssessment) (RiskEvaluation, error) {
	if err := policy.Validate(); err != nil {
		return RiskEvaluation{}, fmt.Errorf("%w: %v", ErrInvalidRiskEvaluation, err)
	}

	evidenceByID := make(map[string]Evidence, len(evidence))
	for _, item := range evidence {
		if err := item.Validate(); err != nil {
			return RiskEvaluation{}, fmt.Errorf("%w: %v", ErrInvalidRiskEvaluation, err)
		}
		if _, exists := evidenceByID[item.ID]; exists {
			return RiskEvaluation{}, fmt.Errorf("%w: duplicate evidence id %q", ErrInvalidRiskEvaluation, item.ID)
		}
		evidenceByID[item.ID] = item
	}

	metricByKey := make(map[string]MetricAssessment, len(metrics))
	for _, metric := range metrics {
		key := riskMetricKey(metric.Dimension, metric.Metric)
		if _, exists := metricByKey[key]; exists {
			return RiskEvaluation{}, fmt.Errorf("%w: duplicate metric assessment %s/%s", ErrInvalidRiskEvaluation, metric.Dimension, metric.Metric)
		}
		metricByKey[key] = metric
	}

	allowed := make(map[string]struct{})
	for _, dimension := range policy.Dimensions {
		for _, metric := range dimension.RequiredMetrics {
			allowed[riskMetricKey(dimension.Dimension, metric)] = struct{}{}
		}
	}
	for key := range metricByKey {
		if _, exists := allowed[key]; !exists {
			return RiskEvaluation{}, fmt.Errorf("%w: metric assessment is not required by policy: %s", ErrInvalidRiskEvaluation, key)
		}
	}

	result := RiskEvaluation{
		Policy:             cloneRiskAssessmentPolicy(policy),
		PolicyVersion:      policy.Version,
		MinimumCoverageBPS: policy.MinimumOverallCoverageBPS,
		Status:             AssessmentInsufficientData,
		Dimensions:         make([]DimensionRiskResult, 0, len(policy.Dimensions)),
		MetricTraces:       make([]MetricAuditTrace, 0),
	}
	weightedCoverage := int64(0)
	weightedScore := int64(0)
	scoredWeight := int64(0)
	anyScoredDimension := false
	allDimensionsComplete := true

	for _, dimensionPolicy := range policy.Dimensions {
		dimensionResult := DimensionRiskResult{
			Dimension:           dimensionPolicy.Dimension,
			WeightBPS:           dimensionPolicy.WeightBPS,
			MinimumCoverageBPS:  dimensionPolicy.MinimumCoverageBPS,
			RequiredMetricCount: len(dimensionPolicy.RequiredMetrics),
			Status:              DimensionAssessmentInsufficient,
		}
		scoreTotal := int64(0)
		invalidated := false

		for _, metricName := range dimensionPolicy.RequiredMetrics {
			metric, supplied := metricByKey[riskMetricKey(dimensionPolicy.Dimension, metricName)]
			if !supplied {
				metric = MetricAssessment{
					Dimension: dimensionPolicy.Dimension,
					Metric:    metricName,
					Status:    EvidenceMissing,
					Severity:  SeverityUnknown,
				}
			}

			if supplied {
				if err := validateMetricAssessment(metric, evidenceByID); err != nil {
					return RiskEvaluation{}, fmt.Errorf("%w: %v", ErrInvalidRiskEvaluation, err)
				}
			}

			trace := MetricAuditTrace{
				Dimension: dimensionPolicy.Dimension,
				Metric:    metricName,
				Status:    metric.Status,
				Severity:  metric.Severity,
			}
			if supplied {
				trace.Evidence = evidenceAuditReferences(metric.EvidenceIDs, evidenceByID)
			} else {
				trace.DecisionReason = "metric_assessment_not_supplied"
			}

			if metric.Status == EvidenceObserved {
				points := severityPoints(policy.SeverityPoints, metric.Severity)
				trace.MappedSeverityPointsBPS = intPointer(points)
				trace.DecisionReason = "observed_severity_mapped"
				dimensionResult.ObservedMetricCount++
				scoreTotal += int64(points)
				result.MetricTraces = append(result.MetricTraces, trace)
				continue
			}

			action := unavailableAction(policy.UnavailableEvidence, metric.Status)
			trace.UnavailableAction = action
			switch action {
			case UnavailableExcludeFromDimensionScore:
				dimensionResult.ExcludedMetrics = append(dimensionResult.ExcludedMetrics, metricName)
				if supplied {
					trace.DecisionReason = "unavailable_evidence_excluded_from_dimension_score"
				}
			case UnavailableInvalidateDimension:
				dimensionResult.InvalidatedMetrics = append(dimensionResult.InvalidatedMetrics, metricName)
				if supplied {
					trace.DecisionReason = "unavailable_evidence_invalidates_dimension"
				}
				invalidated = true
			default:
				return RiskEvaluation{}, fmt.Errorf("%w: no action for evidence status %q", ErrInvalidRiskEvaluation, metric.Status)
			}
			result.MetricTraces = append(result.MetricTraces, trace)
		}

		dimensionResult.CoverageBPS = dimensionResult.ObservedMetricCount * 10000 / dimensionResult.RequiredMetricCount
		weightedCoverage += int64(dimensionPolicy.WeightBPS) * int64(dimensionResult.CoverageBPS)

		coverageMeetsMinimum := dimensionResult.ObservedMetricCount*10000 >= dimensionPolicy.MinimumCoverageBPS*dimensionResult.RequiredMetricCount
		if !invalidated && coverageMeetsMinimum && dimensionResult.ObservedMetricCount > 0 {
			dimensionResult.DecisionReason = "dimension_scored"
			score := int((scoreTotal + int64(dimensionResult.ObservedMetricCount/2)) / int64(dimensionResult.ObservedMetricCount))
			dimensionResult.ScoreBPS = &score
			dimensionResult.Status = DimensionAssessmentComplete
			if dimensionResult.ObservedMetricCount < dimensionResult.RequiredMetricCount {
				dimensionResult.Status = DimensionAssessmentPartial
				allDimensionsComplete = false
			}
			anyScoredDimension = true
			weightedScore += int64(score) * int64(dimensionPolicy.WeightBPS)
			scoredWeight += int64(dimensionPolicy.WeightBPS)
		} else {
			allDimensionsComplete = false
			switch {
			case invalidated:
				dimensionResult.DecisionReason = "dimension_invalidated_by_unavailable_evidence"
			case dimensionResult.ObservedMetricCount == 0:
				dimensionResult.DecisionReason = "no_observed_metrics"
			case !coverageMeetsMinimum:
				dimensionResult.DecisionReason = "dimension_coverage_below_minimum"
			}
			if dimensionResult.ObservedMetricCount > 0 {
				dimensionResult.Status = DimensionAssessmentPartial
			}
		}

		for i := range result.MetricTraces {
			if result.MetricTraces[i].Dimension == dimensionPolicy.Dimension &&
				result.MetricTraces[i].Status == EvidenceObserved && dimensionResult.ScoreBPS != nil {
				result.MetricTraces[i].ContributesToDimensionScore = true
			}
		}
		sort.Strings(dimensionResult.ExcludedMetrics)
		sort.Strings(dimensionResult.InvalidatedMetrics)
		result.Dimensions = append(result.Dimensions, dimensionResult)
	}

	result.OverallCoverageBPS = int((weightedCoverage + 5000) / 10000)
	result.ScoredDimensionWeightBPS = int(scoredWeight)
	overallCoverageMeetsMinimum := result.OverallCoverageBPS >= policy.MinimumOverallCoverageBPS
	if anyScoredDimension && overallCoverageMeetsMinimum && scoredWeight > 0 {
		result.OverallDecisionReason = "aggregate_score_emitted"
		score := int((weightedScore + scoredWeight/2) / scoredWeight)
		result.ScoreBPS = &score
		if allDimensionsComplete {
			result.Status = AssessmentComplete
		} else {
			result.Status = AssessmentPartial
		}
	} else if anyScoredDimension {
		result.Status = AssessmentPartial
		result.OverallDecisionReason = "overall_coverage_below_minimum"
	} else {
		result.OverallDecisionReason = "no_scoreable_dimensions"
	}

	return result, nil
}

func validateMetricAssessment(metric MetricAssessment, evidenceByID map[string]Evidence) error {
	if metric.Dimension == "" || metric.Metric == "" || len(metric.EvidenceIDs) == 0 {
		return fmt.Errorf("metric assessment requires dimension, metric, and evidence references")
	}
	switch metric.Status {
	case EvidenceObserved:
		if metric.Severity == SeverityUnknown || !knownSeverity(metric.Severity) {
			return fmt.Errorf("observed metric %s/%s requires a known severity", metric.Dimension, metric.Metric)
		}
	case EvidenceMissing, EvidenceStale, EvidenceUnsupported, EvidenceConflicted:
		if metric.Severity != SeverityUnknown {
			return fmt.Errorf("unavailable metric %s/%s must use unknown severity", metric.Dimension, metric.Metric)
		}
	default:
		return fmt.Errorf("unknown metric evidence status %q", metric.Status)
	}
	seen := make(map[string]struct{}, len(metric.EvidenceIDs))
	for _, id := range metric.EvidenceIDs {
		if _, exists := seen[id]; exists {
			return fmt.Errorf("duplicate evidence reference %q", id)
		}
		seen[id] = struct{}{}
		item, exists := evidenceByID[id]
		if !exists {
			return fmt.Errorf("unknown evidence reference %q", id)
		}
		if item.Category != string(metric.Dimension) || item.Metric != metric.Metric || item.Status != metric.Status {
			return fmt.Errorf("evidence %q does not match metric dimension, metric, and status", id)
		}
	}
	return nil
}

func unavailableAction(policy UnavailableEvidencePolicy, status EvidenceStatus) UnavailableEvidenceAction {
	switch status {
	case EvidenceMissing:
		return policy.Missing
	case EvidenceStale:
		return policy.Stale
	case EvidenceUnsupported:
		return policy.Unsupported
	case EvidenceConflicted:
		return policy.Conflicted
	default:
		return ""
	}
}

func severityPoints(points SeverityPoints, severity RiskSeverity) int {
	switch severity {
	case SeverityInformative:
		return points.Informational
	case SeverityLow:
		return points.Low
	case SeverityMedium:
		return points.Medium
	case SeverityHigh:
		return points.High
	case SeverityCritical:
		return points.Critical
	default:
		return 0
	}
}

func riskMetricKey(dimension RiskDimension, metric string) string {
	return string(dimension) + "/" + metric
}

func intPointer(value int) *int {
	return &value
}

func evidenceAuditReferences(ids []string, evidenceByID map[string]Evidence) []EvidenceAuditReference {
	ordered := append([]string(nil), ids...)
	sort.Strings(ordered)
	result := make([]EvidenceAuditReference, 0, len(ordered))
	for _, id := range ordered {
		item := evidenceByID[id]
		result = append(result, EvidenceAuditReference{
			ID: item.ID, Status: item.Status, Value: item.Value, Unit: item.Unit,
			Source: item.Source, Reference: item.Reference, ObservedAt: item.ObservedAt,
			Reason: item.Reason,
		})
	}
	return result
}

func cloneRiskAssessmentPolicy(policy RiskAssessmentPolicy) RiskAssessmentPolicy {
	clone := policy
	clone.Dimensions = make([]RiskDimensionPolicy, len(policy.Dimensions))
	for i, dimension := range policy.Dimensions {
		clone.Dimensions[i] = dimension
		clone.Dimensions[i].RequiredMetrics = append([]string(nil), dimension.RequiredMetrics...)
	}
	return clone
}
