package intelligence

import (
	"errors"
	"testing"
	"time"
)

func evaluatorPolicy() RiskAssessmentPolicy {
	return RiskAssessmentPolicy{
		Version: "risk-v1",
		Dimensions: []RiskDimensionPolicy{
			{Dimension: DimensionContract, WeightBPS: 3000, RequiredMetrics: []string{"owner", "proxy"}, MinimumCoverageBPS: 5000},
			{Dimension: DimensionLiquidity, WeightBPS: 4000, RequiredMetrics: []string{"turnover", "trades"}, MinimumCoverageBPS: 5000},
			{Dimension: DimensionTokenomics, WeightBPS: 3000, RequiredMetrics: []string{"circulating", "total"}, MinimumCoverageBPS: 5000},
		},
		MinimumOverallCoverageBPS: 5000,
		SeverityPoints:            SeverityPoints{Informational: 0, Low: 2000, Medium: 5000, High: 7500, Critical: 10000},
		UnavailableEvidence: UnavailableEvidencePolicy{
			Missing:     UnavailableExcludeFromDimensionScore,
			Stale:       UnavailableExcludeFromDimensionScore,
			Unsupported: UnavailableInvalidateDimension,
			Conflicted:  UnavailableInvalidateDimension,
		},
	}
}

func metricEvidence(id string, dimension RiskDimension, metric string, status EvidenceStatus) Evidence {
	item := Evidence{
		ID: id, Category: string(dimension), Metric: metric, Status: status,
	}
	if status == EvidenceObserved {
		item.Value = "1"
		item.Unit = "unit"
		item.Source = "fixture"
		item.Reference = "fixture:" + id
		item.ObservedAt = time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	} else {
		item.Reason = "fixture unavailable"
	}
	return item
}

func completeEvaluatorInput() ([]Evidence, []MetricAssessment) {
	defs := []struct {
		dimension RiskDimension
		metric    string
		severity  RiskSeverity
	}{
		{DimensionContract, "owner", SeverityLow},
		{DimensionContract, "proxy", SeverityMedium},
		{DimensionLiquidity, "turnover", SeverityHigh},
		{DimensionLiquidity, "trades", SeverityMedium},
		{DimensionTokenomics, "circulating", SeverityInformative},
		{DimensionTokenomics, "total", SeverityLow},
	}
	evidence := make([]Evidence, 0, len(defs))
	metrics := make([]MetricAssessment, 0, len(defs))
	for i, def := range defs {
		id := string(rune('a' + i))
		evidence = append(evidence, metricEvidence(id, def.dimension, def.metric, EvidenceObserved))
		metrics = append(metrics, MetricAssessment{
			Dimension: def.dimension, Metric: def.metric, Status: EvidenceObserved,
			Severity: def.severity, EvidenceIDs: []string{id},
		})
	}
	return evidence, metrics
}

func TestEvaluateRiskAssessmentCompleteDeterministic(t *testing.T) {
	policy := evaluatorPolicy()
	evidence, metrics := completeEvaluatorInput()
	first, err := EvaluateRiskAssessment(policy, evidence, metrics)
	if err != nil {
		t.Fatal(err)
	}
	second, err := EvaluateRiskAssessment(policy, evidence, metrics)
	if err != nil {
		t.Fatal(err)
	}
	if first.Status != AssessmentComplete || first.ScoreBPS == nil {
		t.Fatalf("unexpected result status/score: %+v", first)
	}
	if first.OverallDecisionReason != "aggregate_score_emitted" || first.ScoredDimensionWeightBPS != 10000 {
		t.Fatalf("aggregate decision trace is incomplete: %+v", first)
	}
	for _, dimension := range first.Dimensions {
		if dimension.DecisionReason != "dimension_scored" || dimension.MinimumCoverageBPS != 5000 {
			t.Fatalf("dimension decision trace is incomplete: %+v", dimension)
		}
	}
	if *first.ScoreBPS != *second.ScoreBPS || first.OverallCoverageBPS != 10000 {
		t.Fatalf("evaluation is not deterministic: first=%+v second=%+v", first, second)
	}
	if *first.ScoreBPS != 3850 {
		t.Fatalf("score = %d, want 3850", *first.ScoreBPS)
	}
}

func TestEvaluateRiskAssessmentExcludesMissingWithoutImputingZero(t *testing.T) {
	policy := evaluatorPolicy()
	evidence, metrics := completeEvaluatorInput()
	evidence = append(evidence, metricEvidence("missing-owner", DimensionContract, "owner", EvidenceMissing))
	metrics[0] = MetricAssessment{
		Dimension: DimensionContract, Metric: "owner", Status: EvidenceMissing,
		Severity: SeverityUnknown, EvidenceIDs: []string{"missing-owner"},
	}
	result, err := EvaluateRiskAssessment(policy, evidence, metrics)
	if err != nil {
		t.Fatal(err)
	}
	if result.Status != AssessmentPartial || result.ScoreBPS == nil {
		t.Fatalf("expected partial score, got %+v", result)
	}
	if result.Dimensions[0].CoverageBPS != 5000 || len(result.Dimensions[0].ExcludedMetrics) != 1 {
		t.Fatalf("missing metric was not reflected in coverage: %+v", result.Dimensions[0])
	}
	if result.Dimensions[0].ScoreBPS == nil || *result.Dimensions[0].ScoreBPS != 5000 {
		t.Fatalf("dimension score should use only observed proxy severity: %+v", result.Dimensions[0])
	}
}

func TestEvaluateRiskAssessmentInvalidatesDimension(t *testing.T) {
	policy := evaluatorPolicy()
	evidence, metrics := completeEvaluatorInput()
	evidence = append(evidence, metricEvidence("unsupported", DimensionTokenomics, "circulating", EvidenceUnsupported))
	metrics[4] = MetricAssessment{
		Dimension: DimensionTokenomics, Metric: "circulating", Status: EvidenceUnsupported,
		Severity: SeverityUnknown, EvidenceIDs: []string{"unsupported"},
	}
	result, err := EvaluateRiskAssessment(policy, evidence, metrics)
	if err != nil {
		t.Fatal(err)
	}
	tokenomics := result.Dimensions[2]
	if tokenomics.ScoreBPS != nil || tokenomics.Status != DimensionAssessmentPartial || len(tokenomics.InvalidatedMetrics) != 1 {
		t.Fatalf("expected invalidated dimension without score: %+v", tokenomics)
	}
	if tokenomics.DecisionReason != "dimension_invalidated_by_unavailable_evidence" {
		t.Fatalf("unexpected invalidated dimension reason: %s", tokenomics.DecisionReason)
	}
	if result.ScoreBPS == nil || result.Status != AssessmentPartial {
		t.Fatalf("other supported dimensions should remain assessable: %+v", result)
	}
}

func TestEvaluateRiskAssessmentInsufficientOverallCoverageHasNoAggregateScore(t *testing.T) {
	policy := evaluatorPolicy()
	policy.MinimumOverallCoverageBPS = 10000
	evidence, metrics := completeEvaluatorInput()
	metrics = metrics[:len(metrics)-1]
	result, err := EvaluateRiskAssessment(policy, evidence, metrics)
	if err != nil {
		t.Fatal(err)
	}
	if result.OverallCoverageBPS >= policy.MinimumOverallCoverageBPS {
		t.Fatalf("coverage = %d, want below %d", result.OverallCoverageBPS, policy.MinimumOverallCoverageBPS)
	}
	if result.ScoreBPS != nil || result.Status != AssessmentPartial {
		t.Fatalf("overall score must be absent below coverage threshold: %+v", result)
	}
	if result.OverallDecisionReason != "overall_coverage_below_minimum" {
		t.Fatalf("unexpected aggregate decision reason: %s", result.OverallDecisionReason)
	}
}

func TestEvaluateRiskAssessmentRejectsMismatchedEvidence(t *testing.T) {
	policy := evaluatorPolicy()
	evidence, metrics := completeEvaluatorInput()
	evidence[0].Metric = "different"
	if _, err := EvaluateRiskAssessment(policy, evidence, metrics); err == nil {
		t.Fatal("expected mismatched evidence to be rejected")
	}
}

func TestEvaluateRiskAssessmentRejectsUnknownAndDuplicateMetrics(t *testing.T) {
	policy := evaluatorPolicy()
	evidence, metrics := completeEvaluatorInput()
	metrics = append(metrics, metrics[0])
	if _, err := EvaluateRiskAssessment(policy, evidence, metrics); err == nil {
		t.Fatal("expected duplicate metric result to be rejected")
	}
	metrics = metrics[:len(metrics)-1]
	metrics[0].Metric = "not-required"
	if _, err := EvaluateRiskAssessment(policy, evidence, metrics); err == nil {
		t.Fatal("expected non-policy metric to be rejected")
	}
}

func TestEvaluateRiskAssessmentMissingMetricCountsAgainstCoverage(t *testing.T) {
	policy := evaluatorPolicy()
	evidence, metrics := completeEvaluatorInput()
	metrics = metrics[:len(metrics)-1]
	result, err := EvaluateRiskAssessment(policy, evidence, metrics)
	if err != nil {
		t.Fatal(err)
	}
	if result.OverallCoverageBPS >= 10000 {
		t.Fatalf("omitted metric must reduce coverage: %+v", result)
	}
	if result.Dimensions[2].CoverageBPS != 5000 {
		t.Fatalf("tokenomics coverage = %d, want 5000", result.Dimensions[2].CoverageBPS)
	}
}

func TestEvaluateRiskAssessmentWrapsSentinel(t *testing.T) {
	policy := evaluatorPolicy()
	policy.Version = ""
	_, err := EvaluateRiskAssessment(policy, nil, nil)
	if !errors.Is(err, ErrInvalidRiskEvaluation) {
		t.Fatalf("EvaluateRiskAssessment() error = %v, want ErrInvalidRiskEvaluation", err)
	}
}


func TestEvaluateRiskAssessmentAuditTraceCapturesPolicyAndEvidence(t *testing.T) {
	policy := evaluatorPolicy()
	evidence, metrics := completeEvaluatorInput()
	result, err := EvaluateRiskAssessment(policy, evidence, metrics)
	if err != nil {
		t.Fatal(err)
	}
	if result.Policy.Version != policy.Version || len(result.Policy.Dimensions) != len(policy.Dimensions) {
		t.Fatalf("policy snapshot missing from audit result: %+v", result.Policy)
	}
	if len(result.MetricTraces) != len(metrics) {
		t.Fatalf("metric trace count = %d, want %d", len(result.MetricTraces), len(metrics))
	}
	trace := result.MetricTraces[0]
	if trace.Dimension != DimensionContract || trace.Metric != "owner" ||
		trace.Status != EvidenceObserved || trace.Severity != SeverityLow ||
		trace.MappedSeverityPointsBPS == nil || *trace.MappedSeverityPointsBPS != 2000 ||
		!trace.ContributesToDimensionScore || trace.DecisionReason != "observed_severity_mapped" {
		t.Fatalf("unexpected observed metric trace: %+v", trace)
	}
	if len(trace.Evidence) != 1 || trace.Evidence[0].ID != "a" ||
		trace.Evidence[0].Source != "fixture" || trace.Evidence[0].Reference != "fixture:a" ||
		trace.Evidence[0].Value != "1" || trace.Evidence[0].Unit != "unit" {
		t.Fatalf("evidence provenance was not retained in trace: %+v", trace.Evidence)
	}

	// The result owns a policy snapshot rather than aliasing caller-owned slices.
	policy.Dimensions[0].RequiredMetrics[0] = "mutated"
	if result.Policy.Dimensions[0].RequiredMetrics[0] != "owner" {
		t.Fatal("policy snapshot aliases caller-owned required metrics")
	}
}

func TestEvaluateRiskAssessmentAuditTraceExplainsUnavailableAndImplicitMissing(t *testing.T) {
	policy := evaluatorPolicy()
	evidence, metrics := completeEvaluatorInput()
	evidence = append(evidence,
		metricEvidence("stale-owner", DimensionContract, "owner", EvidenceStale),
		metricEvidence("unsupported-circulating", DimensionTokenomics, "circulating", EvidenceUnsupported),
	)
	metrics[0] = MetricAssessment{
		Dimension: DimensionContract, Metric: "owner", Status: EvidenceStale,
		Severity: SeverityUnknown, EvidenceIDs: []string{"stale-owner"},
	}
	metrics[4] = MetricAssessment{
		Dimension: DimensionTokenomics, Metric: "circulating", Status: EvidenceUnsupported,
		Severity: SeverityUnknown, EvidenceIDs: []string{"unsupported-circulating"},
	}
	metrics = metrics[:len(metrics)-1] // tokenomics.total is absent entirely

	result, err := EvaluateRiskAssessment(policy, evidence, metrics)
	if err != nil {
		t.Fatal(err)
	}
	traces := make(map[string]MetricAuditTrace, len(result.MetricTraces))
	for _, trace := range result.MetricTraces {
		traces[riskMetricKey(trace.Dimension, trace.Metric)] = trace
	}
	stale := traces[riskMetricKey(DimensionContract, "owner")]
	if stale.UnavailableAction != UnavailableExcludeFromDimensionScore ||
		stale.DecisionReason != "unavailable_evidence_excluded_from_dimension_score" ||
		len(stale.Evidence) != 1 || stale.Evidence[0].Reason != "fixture unavailable" {
		t.Fatalf("stale evidence trace is incomplete: %+v", stale)
	}
	unsupported := traces[riskMetricKey(DimensionTokenomics, "circulating")]
	if unsupported.UnavailableAction != UnavailableInvalidateDimension ||
		unsupported.DecisionReason != "unavailable_evidence_invalidates_dimension" {
		t.Fatalf("unsupported evidence trace is incomplete: %+v", unsupported)
	}
	missing := traces[riskMetricKey(DimensionTokenomics, "total")]
	if missing.Status != EvidenceMissing || missing.DecisionReason != "metric_assessment_not_supplied" ||
		missing.UnavailableAction != UnavailableExcludeFromDimensionScore || len(missing.Evidence) != 0 {
		t.Fatalf("implicit missing metric trace is incomplete: %+v", missing)
	}
	for _, trace := range result.MetricTraces {
		if trace.Dimension == DimensionTokenomics && trace.Status == EvidenceObserved && trace.ContributesToDimensionScore {
			t.Fatalf("observed metric should not contribute after dimension invalidation: %+v", trace)
		}
	}
}

func TestEvaluateRiskAssessmentAuditTraceIsDeterministicallyOrdered(t *testing.T) {
	policy := evaluatorPolicy()
	evidence, metrics := completeEvaluatorInput()
	first, err := EvaluateRiskAssessment(policy, evidence, metrics)
	if err != nil {
		t.Fatal(err)
	}
	for left, right := 0, len(metrics)-1; left < right; left, right = left+1, right-1 {
		metrics[left], metrics[right] = metrics[right], metrics[left]
		evidence[left], evidence[right] = evidence[right], evidence[left]
	}
	second, err := EvaluateRiskAssessment(policy, evidence, metrics)
	if err != nil {
		t.Fatal(err)
	}
	if len(first.MetricTraces) != len(second.MetricTraces) {
		t.Fatalf("trace lengths differ: %d != %d", len(first.MetricTraces), len(second.MetricTraces))
	}
	for i := range first.MetricTraces {
		a, b := first.MetricTraces[i], second.MetricTraces[i]
		if a.Dimension != b.Dimension || a.Metric != b.Metric || a.Status != b.Status ||
			a.Severity != b.Severity || a.DecisionReason != b.DecisionReason ||
			a.ContributesToDimensionScore != b.ContributesToDimensionScore {
			t.Fatalf("trace order/content differs at %d: %+v != %+v", i, a, b)
		}
	}
}
