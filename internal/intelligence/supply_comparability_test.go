package intelligence

import (
	"testing"
	"time"
)

func comparabilityPolicy() SupplyComparabilityPolicy {
	return SupplyComparabilityPolicy{
		AsOf:               time.Date(2026, 12, 6, 10, 5, 0, 0, time.UTC),
		MaxObservationSkew: 2 * time.Minute,
		MaxObservationAge:  10 * time.Minute,
		MaxRetrievalAge:    5 * time.Minute,
	}
}

func secondSupplyObservation() SupplyObservation {
	o := observedSupply(SupplyCirculating, "123456")
	o.Provenance.SourceID = "other-provider"
	o.Provenance.Reference = "other-reference"
	o.Provenance.ObservedAt = time.Date(2026, 12, 6, 10, 1, 30, 0, time.UTC)
	o.Provenance.RetrievedAt = time.Date(2026, 12, 6, 10, 2, 0, 0, time.UTC)
	return o
}

func TestEvaluateSupplyComparability(t *testing.T) {
	left := observedSupply(SupplyCirculating, "123456")
	right := secondSupplyObservation()
	got, err := EvaluateSupplyComparability("asset-1", left, "asset-1", right, comparabilityPolicy())
	if err != nil {
		t.Fatalf("EvaluateSupplyComparability() error = %v", err)
	}
	if got.Status != SupplyComparable {
		t.Fatalf("status = %q, want %q (reason: %s)", got.Status, SupplyComparable, got.Reason)
	}
}

func TestEvaluateSupplyComparabilityRejectsIncompatibleContext(t *testing.T) {
	tests := []struct {
		name                  string
		leftAsset, rightAsset string
		edit                  func(*SupplyObservation, *SupplyObservation, *SupplyComparabilityPolicy)
		want                  SupplyComparabilityStatus
	}{
		{"different asset", "asset-1", "asset-2", func(_, _ *SupplyObservation, _ *SupplyComparabilityPolicy) {}, SupplyNotComparable},
		{"different metric", "asset-1", "asset-1", func(_, r *SupplyObservation, _ *SupplyComparabilityPolicy) { r.Metric = SupplyTotal }, SupplyNotComparable},
		{"different unit", "asset-1", "asset-1", func(_, r *SupplyObservation, _ *SupplyComparabilityPolicy) { r.Unit = "OTHER" }, SupplyNotComparable},
		{"different definition", "asset-1", "asset-1", func(_, r *SupplyObservation, _ *SupplyComparabilityPolicy) { r.Definition = "different-definition" }, SupplyNotComparable},
		{"observation skew", "asset-1", "asset-1", func(_, r *SupplyObservation, _ *SupplyComparabilityPolicy) {
			r.Provenance.ObservedAt = time.Date(2026, 12, 6, 10, 4, 0, 0, time.UTC)
			r.Provenance.RetrievedAt = time.Date(2026, 12, 6, 10, 4, 30, 0, time.UTC)
		}, SupplyNotComparable},
		{"stale source observation", "asset-1", "asset-1", func(_, _ *SupplyObservation, p *SupplyComparabilityPolicy) { p.MaxObservationAge = time.Minute }, SupplyInsufficientData},
		{"stale retrieval", "asset-1", "asset-1", func(_, _ *SupplyObservation, p *SupplyComparabilityPolicy) { p.MaxRetrievalAge = time.Minute }, SupplyInsufficientData},
		{"future observation", "asset-1", "asset-1", func(l, _ *SupplyObservation, _ *SupplyComparabilityPolicy) {
			l.Provenance.ObservedAt = time.Date(2026, 12, 6, 10, 6, 0, 0, time.UTC)
			l.Provenance.RetrievedAt = time.Date(2026, 12, 6, 10, 6, 30, 0, time.UTC)
		}, SupplyNotComparable},
		{"unavailable observation", "asset-1", "asset-1", func(l, _ *SupplyObservation, _ *SupplyComparabilityPolicy) {
			*l = SupplyObservation{Metric: SupplyCirculating, Status: EvidenceUnsupported, Reason: "not published"}
		}, SupplyInsufficientData},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			left, right, policy := observedSupply(SupplyCirculating, "100"), secondSupplyObservation(), comparabilityPolicy()
			tt.edit(&left, &right, &policy)
			got, err := EvaluateSupplyComparability(tt.leftAsset, left, tt.rightAsset, right, policy)
			if err != nil {
				t.Fatalf("EvaluateSupplyComparability() error = %v", err)
			}
			if got.Status != tt.want {
				t.Fatalf("status = %q, want %q (reason: %s)", got.Status, tt.want, got.Reason)
			}
		})
	}
}

func TestEvaluateSupplyComparabilityRejectsInvalidPolicy(t *testing.T) {
	policy := comparabilityPolicy()
	policy.MaxObservationSkew = 0
	if _, err := EvaluateSupplyComparability("asset-1", observedSupply(SupplyCirculating, "1"), "asset-1", secondSupplyObservation(), policy); err == nil {
		t.Fatal("expected invalid policy to fail")
	}
}

func TestEvaluateSupplyComparabilityDoesNotCompareDifferentMetricKinds(t *testing.T) {
	left := observedSupply(SupplyCirculating, "50")
	right := observedSupply(SupplyTotal, "100")
	got, err := EvaluateSupplyComparability("asset-1", left, "asset-1", right, comparabilityPolicy())
	if err != nil {
		t.Fatalf("EvaluateSupplyComparability() error = %v", err)
	}
	if got.Status != SupplyNotComparable {
		t.Fatalf("status = %q, want %q", got.Status, SupplyNotComparable)
	}
}
