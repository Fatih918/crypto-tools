package experiment

import (
	"strings"
	"testing"
	"time"
)

func marketRegimeArtifactFixture(t *testing.T) MarketRegimeArtifact {
	t.Helper()
	start := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	policy := MarketRegimePolicy{
		Version: MarketRegimePolicyVersion, LookbackBars: 3, MinimumBars: 3, BarIntervalSeconds: 3600,
		TrendThresholdPercent: "1", LowVolatilityMaximumPct: "2", HighVolatilityMinimumPct: "3",
		LowLiquidityMaximumQuote: "500", HighLiquidityMinimumQuote: "1000",
	}
	observations := []MarketRegimeObservation{
		{ClosedAt: start.Add(time.Hour), High: "101", Low: "99", Close: "100", QuoteVolume: "1000"},
		{ClosedAt: start.Add(2 * time.Hour), High: "102", Low: "100", Close: "101", QuoteVolume: "1200"},
		{ClosedAt: start.Add(3 * time.Hour), High: "103", Low: "101", Close: "102", QuoteVolume: "1400"},
	}
	classification, err := BuildMarketRegime(strings.Repeat("a", 64), start.Add(3*time.Hour), observations, policy)
	if err != nil {
		t.Fatalf("BuildMarketRegime: %v", err)
	}
	artifact, err := BuildMarketRegimeArtifact("binance_spot", "BTCUSDT", "1h", classification)
	if err != nil {
		t.Fatalf("BuildMarketRegimeArtifact: %v", err)
	}
	return artifact
}

func TestMarketRegimeArtifactDeterministicAndValidated(t *testing.T) {
	artifact := marketRegimeArtifactFixture(t)
	if err := artifact.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	replay, err := BuildMarketRegimeArtifact(artifact.ProviderID, artifact.InstrumentID, artifact.Timeframe, artifact.Classification)
	if err != nil {
		t.Fatalf("rebuild: %v", err)
	}
	if replay.Fingerprint != artifact.Fingerprint || replay.PolicyFingerprint != artifact.PolicyFingerprint {
		t.Fatal("artifact identity is not deterministic")
	}
}

func TestMarketRegimeArtifactRejectsTampering(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*MarketRegimeArtifact)
	}{
		{"provider", func(a *MarketRegimeArtifact) { a.ProviderID = "other" }},
		{"dataset", func(a *MarketRegimeArtifact) { a.DatasetFingerprint = strings.Repeat("b", 64) }},
		{"classification", func(a *MarketRegimeArtifact) { a.Classification.Trend = MarketRegimeDown }},
		{"policy fingerprint", func(a *MarketRegimeArtifact) { a.PolicyFingerprint = strings.Repeat("c", 64) }},
		{"artifact fingerprint", func(a *MarketRegimeArtifact) { a.Fingerprint = strings.Repeat("d", 64) }},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			artifact := marketRegimeArtifactFixture(t)
			test.mutate(&artifact)
			if err := artifact.Validate(); err == nil {
				t.Fatal("expected tampered artifact to be rejected")
			}
		})
	}
}
