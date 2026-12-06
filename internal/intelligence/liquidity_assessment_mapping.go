package intelligence

import (
	"errors"
	"fmt"
	"strings"
)

var ErrInvalidLiquidityAssessmentMapping = errors.New("invalid liquidity assessment mapping")

const (
	LiquidityMetricQuoteTurnover = "quote_turnover"
	LiquidityMetricTradeCount    = "trade_count_total"
)

// LiquidityMetricSeverityPolicy is supplied by the caller. The mapper does not
// invent risk thresholds or infer severity from raw venue activity values.
type LiquidityMetricSeverityPolicy struct {
	QuoteTurnover RiskSeverity
	TradeCount    RiskSeverity
}

// LiquidityAssessmentMapping keeps the source metrics and freshness result
// alongside the evidence and metric assessments produced for the risk engine.
type LiquidityAssessmentMapping struct {
	Metrics           LiquidityMetrics
	Freshness         LiquidityFreshness
	Evidence          []Evidence
	MetricAssessments []MetricAssessment
}

// MapLiquidityWindowToRiskAssessments maps two venue-reported activity metrics
// into evidence and liquidity-dimension assessments. Complete values are
// observed only when the window is fresh and the corresponding total is
// complete. Severity for observed values must come from an explicit caller
// policy; incomplete or stale values never receive a numeric severity.
func MapLiquidityWindowToRiskAssessments(
	window LiquidityWindow,
	freshnessPolicy LiquidityFreshnessPolicy,
	evidenceIDPrefix string,
	severityPolicy LiquidityMetricSeverityPolicy,
) (LiquidityAssessmentMapping, error) {
	var result LiquidityAssessmentMapping
	if strings.TrimSpace(evidenceIDPrefix) == "" || evidenceIDPrefix != strings.TrimSpace(evidenceIDPrefix) {
		return result, fmt.Errorf("%w: a canonical evidence ID prefix is required", ErrInvalidLiquidityAssessmentMapping)
	}

	metrics, err := CalculateLiquidityMetrics(window)
	if err != nil {
		return result, fmt.Errorf("%w: calculate metrics: %v", ErrInvalidLiquidityAssessmentMapping, err)
	}
	freshness, err := EvaluateLiquidityFreshness(window, freshnessPolicy)
	if err != nil {
		return result, fmt.Errorf("%w: evaluate freshness: %v", ErrInvalidLiquidityAssessmentMapping, err)
	}
	result.Metrics = metrics
	result.Freshness = freshness

	result.Evidence = make([]Evidence, 0, 2)
	result.MetricAssessments = make([]MetricAssessment, 0, 2)
	quote := mappedLiquidityMetric{
		name: LiquidityMetricQuoteTurnover, value: metrics.QuoteTurnover,
		unit: "quote_volume_in_instrument_quote_asset", complete: metrics.QuoteTurnoverComplete,
		severity: severityPolicy.QuoteTurnover,
		coverage: fmt.Sprintf(
			"expected_intervals=%d observed_intervals=%d missing_intervals=%d valid_candles=%d suspect_candles=%d quote_volume_observed_candles=%d quote_volume_missing_candles=%d",
			metrics.ExpectedIntervals, metrics.ObservedIntervals, metrics.MissingIntervals,
			metrics.ValidCandles, metrics.SuspectCandles, metrics.QuoteVolumeObservedCandles,
			metrics.QuoteVolumeMissingCandles,
		),
	}
	trades := mappedLiquidityMetric{
		name: LiquidityMetricTradeCount, value: metrics.TradeCountTotal,
		unit: "trades", complete: metrics.TradeCountComplete,
		severity: severityPolicy.TradeCount,
		coverage: fmt.Sprintf(
			"expected_intervals=%d observed_intervals=%d missing_intervals=%d valid_candles=%d suspect_candles=%d trade_count_observed_candles=%d trade_count_missing_candles=%d",
			metrics.ExpectedIntervals, metrics.ObservedIntervals, metrics.MissingIntervals,
			metrics.ValidCandles, metrics.SuspectCandles, metrics.TradeCountObservedCandles,
			metrics.TradeCountMissingCandles,
		),
	}

	for _, item := range []mappedLiquidityMetric{quote, trades} {
		evidence, assessment, err := mapOneLiquidityMetric(window, freshness, evidenceIDPrefix, item)
		if err != nil {
			return LiquidityAssessmentMapping{}, err
		}
		result.Evidence = append(result.Evidence, evidence)
		result.MetricAssessments = append(result.MetricAssessments, assessment)
	}
	return result, nil
}

type mappedLiquidityMetric struct {
	name     string
	value    string
	unit     string
	complete bool
	severity RiskSeverity
	coverage string
}

func mapOneLiquidityMetric(
	window LiquidityWindow,
	freshness LiquidityFreshness,
	idPrefix string,
	metric mappedLiquidityMetric,
) (Evidence, MetricAssessment, error) {
	status := EvidenceObserved
	severity := metric.severity
	value := metric.value
	unit := metric.unit
	reason := ""

	switch {
	case freshness.Status == LiquidityFreshnessStale:
		status = EvidenceStale
		severity = SeverityUnknown
		value = ""
		unit = ""
		reason = "liquidity_window_stale: " + metric.coverage
	case freshness.Status == LiquidityFreshnessUnknown:
		status = EvidenceMissing
		severity = SeverityUnknown
		value = ""
		unit = ""
		reason = "liquidity_freshness_unknown: " + metric.coverage
	case !metric.complete:
		status = EvidenceMissing
		severity = SeverityUnknown
		value = ""
		unit = ""
		reason = "liquidity_metric_incomplete: " + metric.coverage
	default:
		if !knownSeverity(severity) || severity == SeverityUnknown {
			return Evidence{}, MetricAssessment{}, fmt.Errorf(
				"%w: observed metric %q requires an explicit known severity",
				ErrInvalidLiquidityAssessmentMapping, metric.name,
			)
		}
	}

	evidence := Evidence{
		ID: idPrefix + ":" + metric.name, Category: string(DimensionLiquidity),
		Metric: metric.name, Status: status, Value: value, Unit: unit,
		Source: window.Provenance.SourceID, Reference: window.Provenance.Reference,
		ObservedAt: window.Provenance.ObservedAt, Reason: reason,
	}
	if err := evidence.Validate(); err != nil {
		return Evidence{}, MetricAssessment{}, fmt.Errorf("%w: %v", ErrInvalidLiquidityAssessmentMapping, err)
	}
	assessment := MetricAssessment{
		Dimension: DimensionLiquidity, Metric: metric.name, Status: status,
		Severity: severity, EvidenceIDs: []string{evidence.ID},
	}
	return evidence, assessment, nil
}
