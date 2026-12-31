package experiment

import (
	"strings"
	"testing"
	"time"
)

func marketRegimeFixture() (string, time.Time, []MarketRegimeObservation, MarketRegimePolicy) {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	observations := []MarketRegimeObservation{
		{ClosedAt: start, High: "101", Low: "99", Close: "100", QuoteVolume: "1000"},
		{ClosedAt: start.Add(time.Hour), High: "102", Low: "100", Close: "101", QuoteVolume: "1200"},
		{ClosedAt: start.Add(2 * time.Hour), High: "103", Low: "101", Close: "102", QuoteVolume: "1400"},
	}
	policy := MarketRegimePolicy{
		Version: MarketRegimePolicyVersion, LookbackBars: 3, MinimumBars: 3, BarIntervalSeconds: 3600,
		TrendThresholdPercent: "1", LowVolatilityMaximumPct: "2", HighVolatilityMinimumPct: "3",
		LowLiquidityMaximumQuote: "500", HighLiquidityMinimumQuote: "1000",
	}
	return strings.Repeat("a", 64), start.Add(2 * time.Hour), observations, policy
}

func TestBuildMarketRegimeUsesOnlyCompletedTrailingObservations(t *testing.T) {
	dataset, evaluatedAt, observations, policy := marketRegimeFixture()
	got, err := BuildMarketRegime(dataset, evaluatedAt, observations, policy)
	if err != nil {
		t.Fatalf("BuildMarketRegime() error = %v", err)
	}
	if got.Status != MarketRegimeSufficient || got.Trend != MarketRegimeUp ||
		got.Volatility != MarketVolatilityLow || got.Liquidity != MarketLiquidityHigh {
		t.Fatalf("unexpected regime classification: %+v", got)
	}
	if got.WindowEnd.After(evaluatedAt) || got.SampleCount != 3 || len(got.Fingerprint) != 64 {
		t.Fatalf("classification has invalid temporal or identity metadata: %+v", got)
	}
	replayed, err := BuildMarketRegime(dataset, evaluatedAt, observations, policy)
	if err != nil || replayed.Fingerprint != got.Fingerprint {
		t.Fatalf("classification is not deterministic: replay=%+v err=%v", replayed, err)
	}
}

func TestBuildMarketRegimeReturnsUnknownForInsufficientSamples(t *testing.T) {
	dataset, evaluatedAt, observations, policy := marketRegimeFixture()
	policy.LookbackBars = 4
	policy.MinimumBars = 4
	got, err := BuildMarketRegime(dataset, evaluatedAt, observations, policy)
	if err != nil {
		t.Fatalf("BuildMarketRegime() error = %v", err)
	}
	if got.Status != MarketRegimeInsufficient || got.Trend != MarketRegimeUnknown ||
		got.Volatility != MarketVolatilityUnknown || got.Liquidity != MarketLiquidityUnknown {
		t.Fatalf("insufficient evidence must remain explicitly unknown: %+v", got)
	}
	if got.TrendReturnPercent != "" || got.AverageRangePercent != "" || got.AverageQuoteVolume != "" {
		t.Fatalf("insufficient evidence must not expose derived metrics: %+v", got)
	}
}

func TestBuildMarketRegimeRejectsFutureGapAndInvalidOHLC(t *testing.T) {
	dataset, evaluatedAt, observations, policy := marketRegimeFixture()
	tests := []struct {
		name         string
		at           time.Time
		observations []MarketRegimeObservation
	}{
		{name: "future observation", at: evaluatedAt.Add(-time.Hour), observations: observations},
		{name: "timestamp gap", at: evaluatedAt.Add(time.Hour), observations: func() []MarketRegimeObservation {
			v := append([]MarketRegimeObservation(nil), observations...)
			v[2].ClosedAt = v[2].ClosedAt.Add(time.Hour)
			return v
		}()},
		{name: "invalid candle range", at: evaluatedAt, observations: func() []MarketRegimeObservation {
			v := append([]MarketRegimeObservation(nil), observations...)
			v[1].High = "99"
			return v
		}()},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if _, err := BuildMarketRegime(dataset, test.at, test.observations, policy); err == nil {
				t.Fatal("expected fail-closed validation error")
			}
		})
	}
}

func TestMarketRegimePolicyRejectsOverlappingBands(t *testing.T) {
	_, _, _, policy := marketRegimeFixture()
	policy.LowVolatilityMaximumPct = "3"
	if err := policy.Validate(); err == nil {
		t.Fatal("overlapping volatility thresholds must be rejected")
	}
}


func TestBuildMarketRegimeSerializesRepeatingDerivedDecimals(t *testing.T) {
	dataset, evaluatedAt, observations, policy := marketRegimeFixture()
	first, err := BuildMarketRegime(dataset, evaluatedAt, observations, policy)
	if err != nil {
		t.Fatalf("BuildMarketRegime: %v", err)
	}
	second, err := BuildMarketRegime(dataset, evaluatedAt, observations, policy)
	if err != nil {
		t.Fatalf("replay BuildMarketRegime: %v", err)
	}
	if first.TrendReturnPercent == "" || first.AverageRangePercent == "" || first.AverageQuoteVolume == "" {
		t.Fatalf("sufficient classification omitted a derived metric: %+v", first)
	}
	if first.Fingerprint != second.Fingerprint ||
		first.TrendReturnPercent != second.TrendReturnPercent ||
		first.AverageRangePercent != second.AverageRangePercent ||
		first.AverageQuoteVolume != second.AverageQuoteVolume {
		t.Fatalf("derived metric serialization is not deterministic: first=%+v second=%+v", first, second)
	}
}
