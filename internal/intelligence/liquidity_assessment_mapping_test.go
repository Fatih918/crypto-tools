package intelligence

import (
	"errors"
	"testing"
	"time"
)

func TestMapLiquidityWindowToRiskAssessmentsMapsCompleteFreshMetrics(t *testing.T) {
	window := mappingTestWindow()
	result, err := MapLiquidityWindowToRiskAssessments(
		window,
		mappingFreshnessPolicy(window),
		"assessment-1",
		LiquidityMetricSeverityPolicy{QuoteTurnover: SeverityLow, TradeCount: SeverityMedium},
	)
	if err != nil {
		t.Fatalf("MapLiquidityWindowToRiskAssessments(): %v", err)
	}
	if result.Freshness.Status != LiquidityFreshnessFresh || len(result.Evidence) != 2 || len(result.MetricAssessments) != 2 {
		t.Fatalf("unexpected mapping result: %+v", result)
	}
	quote := result.Evidence[0]
	if quote.ID != "assessment-1:"+LiquidityMetricQuoteTurnover || quote.Status != EvidenceObserved ||
		quote.Value != "125.25" || quote.Unit != "quote_volume_in_instrument_quote_asset" ||
		quote.Source != window.ProviderID || quote.Reference != window.Provenance.Reference {
		t.Fatalf("unexpected quote-turnover evidence: %+v", quote)
	}
	trades := result.Evidence[1]
	if trades.Metric != LiquidityMetricTradeCount || trades.Status != EvidenceObserved ||
		trades.Value != "30" || trades.Unit != "trades" {
		t.Fatalf("unexpected trade-count evidence: %+v", trades)
	}
	if result.MetricAssessments[0].Severity != SeverityLow || result.MetricAssessments[1].Severity != SeverityMedium {
		t.Fatalf("caller-provided severities were not preserved: %+v", result.MetricAssessments)
	}
}

func TestMapLiquidityWindowToRiskAssessmentsPreservesIncompleteCoverage(t *testing.T) {
	window := mappingTestWindow()
	window.Candles = window.Candles[:1]
	result, err := MapLiquidityWindowToRiskAssessments(
		window,
		mappingFreshnessPolicy(window),
		"assessment-2",
		LiquidityMetricSeverityPolicy{},
	)
	if err != nil {
		t.Fatalf("MapLiquidityWindowToRiskAssessments(): %v", err)
	}
	for i, evidence := range result.Evidence {
		if evidence.Status != EvidenceMissing || evidence.Value != "" || evidence.Unit != "" || evidence.Reason == "" {
			t.Fatalf("metric %d should be explicit missing evidence: %+v", i, evidence)
		}
		if result.MetricAssessments[i].Severity != SeverityUnknown {
			t.Fatalf("unavailable metric received severity: %+v", result.MetricAssessments[i])
		}
	}
	if result.Metrics.MissingIntervals != 1 {
		t.Fatalf("missing interval count was lost: %+v", result.Metrics)
	}
}

func TestMapLiquidityWindowToRiskAssessmentsMarksStaleMetrics(t *testing.T) {
	window := mappingTestWindow()
	policy := mappingFreshnessPolicy(window)
	policy.MaxSourceAge = time.Minute
	result, err := MapLiquidityWindowToRiskAssessments(
		window, policy, "assessment-3", LiquidityMetricSeverityPolicy{},
	)
	if err != nil {
		t.Fatalf("MapLiquidityWindowToRiskAssessments(): %v", err)
	}
	for i, evidence := range result.Evidence {
		if evidence.Status != EvidenceStale || evidence.Reason == "" || evidence.Value != "" {
			t.Fatalf("metric %d should be stale: %+v", i, evidence)
		}
		if result.MetricAssessments[i].Status != EvidenceStale || result.MetricAssessments[i].Severity != SeverityUnknown {
			t.Fatalf("stale metric assessment is incorrect: %+v", result.MetricAssessments[i])
		}
	}
}

func TestMapLiquidityWindowToRiskAssessmentsRequiresExplicitSeverityForObservedValues(t *testing.T) {
	window := mappingTestWindow()
	_, err := MapLiquidityWindowToRiskAssessments(
		window, mappingFreshnessPolicy(window), "assessment-4",
		LiquidityMetricSeverityPolicy{QuoteTurnover: SeverityLow},
	)
	if !errors.Is(err, ErrInvalidLiquidityAssessmentMapping) {
		t.Fatalf("error = %v, want ErrInvalidLiquidityAssessmentMapping", err)
	}
}

func TestMapLiquidityWindowToRiskAssessmentsRejectsInvalidPrefixAndFreshness(t *testing.T) {
	window := mappingTestWindow()
	policy := mappingFreshnessPolicy(window)
	if _, err := MapLiquidityWindowToRiskAssessments(window, policy, " ", LiquidityMetricSeverityPolicy{}); !errors.Is(err, ErrInvalidLiquidityAssessmentMapping) {
		t.Fatalf("invalid prefix error = %v", err)
	}
	policy.MaxCandleAge = 0
	if _, err := MapLiquidityWindowToRiskAssessments(
		window, policy, "assessment-5",
		LiquidityMetricSeverityPolicy{QuoteTurnover: SeverityLow, TradeCount: SeverityLow},
	); !errors.Is(err, ErrInvalidLiquidityAssessmentMapping) {
		t.Fatalf("invalid freshness policy error = %v", err)
	}
}

func mappingTestWindow() LiquidityWindow {
	from := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	quoteA, quoteB := "100.25", "25.00"
	tradesA, tradesB := int64(10), int64(20)
	return LiquidityWindow{
		ProviderID: "binance_spot", InstrumentID: "instrument-btc-usdt",
		Timeframe: "1m", IntervalSeconds: 60, From: from, To: from.Add(2 * time.Minute),
		Provenance: SourceProvenance{
			SourceID: "binance_spot", Reference: "market-data:binance_spot:instrument-btc-usdt:1m",
			ObservedAt: from, RetrievedAt: from.Add(30 * time.Second),
		},
		Candles: []LiquidityCandle{
			{OpenTime: from, QuoteVolume: &quoteA, TradeCount: &tradesA, IsFinal: true, QualityStatus: "valid"},
			{OpenTime: from.Add(time.Minute), QuoteVolume: &quoteB, TradeCount: &tradesB, IsFinal: true, QualityStatus: "valid"},
		},
	}
}

func mappingFreshnessPolicy(window LiquidityWindow) LiquidityFreshnessPolicy {
	return LiquidityFreshnessPolicy{
		AsOf: window.To.Add(time.Minute), MaxSourceAge: time.Hour,
		MaxRetrievalAge: time.Hour, MaxCandleAge: time.Hour,
	}
}


func TestMapLiquidityWindowToRiskAssessmentsPreservesProvenanceSourceID(t *testing.T) {
	window := mappingTestWindow()
	window.Provenance.SourceID = "market-data-source-v2"

	result, err := MapLiquidityWindowToRiskAssessments(
		window,
		mappingFreshnessPolicy(window),
		"assessment-source",
		LiquidityMetricSeverityPolicy{QuoteTurnover: SeverityLow, TradeCount: SeverityLow},
	)
	if err != nil {
		t.Fatalf("MapLiquidityWindowToRiskAssessments(): %v", err)
	}
	for _, evidence := range result.Evidence {
		if evidence.Source != window.Provenance.SourceID {
			t.Fatalf("evidence source = %q, want provenance source %q", evidence.Source, window.Provenance.SourceID)
		}
		if evidence.Source == window.ProviderID {
			t.Fatal("evidence source must not be inferred from provider ID")
		}
	}
}
