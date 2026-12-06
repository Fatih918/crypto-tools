package intelligence

import (
	"testing"
	"time"
)

func observedSupply(metric SupplyMetric, value string) SupplyObservation {
	return SupplyObservation{
		Metric: metric, Status: EvidenceObserved, Value: value,
		Unit: "TOKEN", Definition: "circulating-v1",
		Provenance: SourceProvenance{
			SourceID: "provider", Reference: "asset-supply",
			ObservedAt:  time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC),
			RetrievedAt: time.Date(2026, 12, 6, 10, 1, 0, 0, time.UTC),
		},
	}
}

func validTokenomicsSnapshot() TokenomicsSnapshot {
	return TokenomicsSnapshot{
		AssetID:     "asset-1",
		Circulating: observedSupply(SupplyCirculating, "123456.000000000000000001"),
		Total:       observedSupply(SupplyTotal, "1000000"),
		Max:         SupplyObservation{Metric: SupplyMax, Status: EvidenceUnsupported, Reason: "source does not publish a maximum supply"},
	}
}

func TestTokenomicsSnapshotValidate(t *testing.T) {
	if err := validTokenomicsSnapshot().Validate(); err != nil {
		t.Fatalf("Validate() error = %v", err)
	}
}

func TestTokenomicsSnapshotRejectsInvalidObservations(t *testing.T) {
	tests := []struct {
		name string
		edit func(*TokenomicsSnapshot)
	}{
		{name: "missing asset id", edit: func(s *TokenomicsSnapshot) { s.AssetID = "" }},
		{name: "negative supply", edit: func(s *TokenomicsSnapshot) { s.Circulating.Value = "-1" }},
		{name: "exponent notation", edit: func(s *TokenomicsSnapshot) { s.Circulating.Value = "1e6" }},
		{name: "fraction notation", edit: func(s *TokenomicsSnapshot) { s.Circulating.Value = "1/2" }},
		{name: "missing unit", edit: func(s *TokenomicsSnapshot) { s.Circulating.Unit = "" }},
		{name: "missing definition", edit: func(s *TokenomicsSnapshot) { s.Circulating.Definition = "" }},
		{name: "missing provenance", edit: func(s *TokenomicsSnapshot) { s.Circulating.Provenance = SourceProvenance{} }},
		{name: "unavailable with value", edit: func(s *TokenomicsSnapshot) { s.Max.Value = "10" }},
		{name: "unavailable without reason", edit: func(s *TokenomicsSnapshot) { s.Max.Reason = "" }},
		{name: "wrong metric", edit: func(s *TokenomicsSnapshot) { s.Total.Metric = SupplyMax }},
		{name: "unknown status", edit: func(s *TokenomicsSnapshot) { s.Total.Status = "unknown" }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			snapshot := validTokenomicsSnapshot()
			tt.edit(&snapshot)
			if err := snapshot.Validate(); err == nil {
				t.Fatal("expected invalid tokenomics snapshot to fail")
			}
		})
	}
}

func TestTokenomicsSnapshotAllowsDistinctDefinitionsWithoutComparingThem(t *testing.T) {
	snapshot := validTokenomicsSnapshot()
	snapshot.Circulating.Definition = "circulating-excludes-vesting-v2"
	snapshot.Total.Definition = "total-includes-vesting-v1"
	if err := snapshot.Validate(); err != nil {
		t.Fatalf("Validate() must not infer comparability from different definitions: %v", err)
	}
}
