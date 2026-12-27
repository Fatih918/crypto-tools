package experiment

import (
	"github.com/Fatih918/crypto-tools/internal/backtest"
	"strings"
	"testing"
)

func comparisonMetricsFixture(t *testing.T) (ResearchComparisonIdentity, ResearchComparisonCohort, []ResearchComparisonMetricsSource) {
	t.Helper()
	identity := validResearchComparisonIdentity()
	refs := validResearchComparisonSources()
	cohort, err := BuildResearchComparisonCohort(identity, refs)
	if err != nil {
		t.Fatal(err)
	}
	sources := []ResearchComparisonMetricsSource{
		{Source: refs[0], Metrics: backtest.PerformanceMetrics{Policy: identity.MetricPolicy, TradeMetricsStatus: backtest.MetricAvailable, TradeCount: 10, NetExpectancyPerTrade: "2.5", ProfitFactorStatus: backtest.MetricAvailable, ProfitFactor: "1.5", TotalReturnPercent: "12", MaxDrawdownPercent: "4", ExposurePercent: "20", BenchmarkStatus: backtest.MetricAvailable, BenchmarkReturnPercent: "5", ExcessReturnPercent: "7", AverageRealizedR: "0.8"}},
		{Source: refs[1], Metrics: backtest.PerformanceMetrics{Policy: identity.MetricPolicy, TradeMetricsStatus: backtest.MetricUnavailable, ProfitFactorStatus: backtest.MetricUnavailable, TotalReturnPercent: "-2", MaxDrawdownPercent: "8", ExposurePercent: "10", BenchmarkStatus: backtest.MetricUnavailable}},
	}
	return identity, cohort, sources
}
func findResearchMetric(t *testing.T, report ResearchComparisonMetricsReport, name ResearchComparisonMetricName) ResearchComparisonMetricSeries {
	t.Helper()
	for _, item := range report.Series {
		if item.Name == name {
			return item
		}
	}
	t.Fatalf("metric %s not found", name)
	return ResearchComparisonMetricSeries{}
}
func TestBuildResearchComparisonMetricsPreservesAvailabilityAndSummarizes(t *testing.T) {
	identity, cohort, sources := comparisonMetricsFixture(t)
	report, err := BuildResearchComparisonMetrics(identity, cohort, sources)
	if err != nil {
		t.Fatal(err)
	}
	if report.SourceCount != 2 || report.CohortFingerprint != cohort.Fingerprint {
		t.Fatalf("unexpected report: %+v", report)
	}
	returns := findResearchMetric(t, report, ResearchMetricTotalReturnPercent)
	if returns.Summary.Mean != "5" || returns.Summary.Median != "5" || returns.Summary.Minimum != "-2" || returns.Summary.Maximum != "12" {
		t.Fatalf("unexpected return summary: %+v", returns.Summary)
	}
	expectancy := findResearchMetric(t, report, ResearchMetricNetExpectancy)
	if expectancy.Summary.Status != backtest.MetricAvailable || expectancy.Summary.AvailableCount != 1 || expectancy.Summary.UnavailableCount != 1 || expectancy.Summary.Mean != "2.5" {
		t.Fatalf("unavailable expectancy was treated as zero: %+v", expectancy.Summary)
	}
	pf := findResearchMetric(t, report, ResearchMetricProfitFactor)
	if pf.Summary.AvailableCount != 1 || pf.Summary.UnavailableCount != 1 {
		t.Fatalf("profit factor availability lost: %+v", pf.Summary)
	}
}
func TestBuildResearchComparisonMetricsRejectsMismatchedOrCorruptSources(t *testing.T) {
	identity, cohort, sources := comparisonMetricsFixture(t)
	tests := []struct {
		name   string
		mutate func([]ResearchComparisonMetricsSource)
	}{
		{name: "missing source", mutate: func(s []ResearchComparisonMetricsSource) { s[0].Source.SourceID = "missing" }},
		{name: "foreign evidence", mutate: func(s []ResearchComparisonMetricsSource) { s[0].Source.EvidenceFingerprint = strings.Repeat("9", 64) }},
		{name: "wrong policy", mutate: func(s []ResearchComparisonMetricsSource) { s[0].Metrics.Policy.Version++ }},
		{name: "undefined with value", mutate: func(s []ResearchComparisonMetricsSource) { s[0].Metrics.ProfitFactorStatus = backtest.MetricUndefined }},
		{name: "invalid decimal", mutate: func(s []ResearchComparisonMetricsSource) { s[0].Metrics.TotalReturnPercent = "not-a-number" }},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			input := append([]ResearchComparisonMetricsSource(nil), sources...)
			tc.mutate(input)
			if _, err := BuildResearchComparisonMetrics(identity, cohort, input); err == nil {
				t.Fatal("invalid sources accepted")
			}
		})
	}
}
func TestBuildResearchComparisonMetricsRejectsInvalidCohortFingerprint(t *testing.T) {
	identity, cohort, sources := comparisonMetricsFixture(t)
	cohort.Fingerprint = strings.Repeat("0", 64)
	if _, err := BuildResearchComparisonMetrics(identity, cohort, sources); err == nil {
		t.Fatal("corrupt cohort fingerprint accepted")
	}
}

func TestBuildResearchComparisonMetricsKeepsUndefinedSeparateFromUnavailable(t *testing.T) {
	identity, cohort, sources := comparisonMetricsFixture(t)
	for i := range sources {
		sources[i].Metrics.TradeMetricsStatus = backtest.MetricAvailable
		sources[i].Metrics.TradeCount = 3
		sources[i].Metrics.NetExpectancyPerTrade = "0"
		sources[i].Metrics.AverageRealizedR = "0"
		sources[i].Metrics.ProfitFactorStatus = backtest.MetricUndefined
		sources[i].Metrics.ProfitFactor = ""
	}
	report, err := BuildResearchComparisonMetrics(identity, cohort, sources)
	if err != nil {
		t.Fatal(err)
	}
	summary := findResearchMetric(t, report, ResearchMetricProfitFactor).Summary
	if summary.Status != backtest.MetricUndefined || summary.UndefinedCount != 2 || summary.UnavailableCount != 0 || summary.Mean != "" {
		t.Fatalf("undefined values were not preserved: %+v", summary)
	}
}
