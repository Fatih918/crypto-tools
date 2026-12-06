package intelligence

import (
	"fmt"
	"strings"
	"time"
)

type SupplyComparabilityStatus string

const (
	SupplyComparable         SupplyComparabilityStatus = "comparable"
	SupplyNotComparable      SupplyComparabilityStatus = "not_comparable"
	SupplyInsufficientData   SupplyComparabilityStatus = "insufficient_data"
)

type SupplyComparabilityPolicy struct {
	AsOf              time.Time
	MaxObservationSkew time.Duration
	MaxObservationAge  time.Duration
	MaxRetrievalAge    time.Duration
}

type SupplyComparability struct {
	Status SupplyComparabilityStatus
	Reason string
}

// EvaluateSupplyComparability determines whether two observations of the same
// supply metric for the same canonical asset can be compared. It never computes
// a ratio or compares circulating, total, and maximum supply across metrics.
func EvaluateSupplyComparability(
	leftAssetID string,
	left SupplyObservation,
	rightAssetID string,
	right SupplyObservation,
	policy SupplyComparabilityPolicy,
) (SupplyComparability, error) {
	if policy.AsOf.IsZero() || policy.MaxObservationSkew <= 0 ||
		policy.MaxObservationAge <= 0 || policy.MaxRetrievalAge <= 0 {
		return SupplyComparability{}, fmt.Errorf("%w: comparability policy requires as_of and positive age limits", ErrInvalidTokenomics)
	}
	if err := left.validate(left.Metric); err != nil {
		return SupplyComparability{}, fmt.Errorf("left observation: %w", err)
	}
	if err := right.validate(right.Metric); err != nil {
		return SupplyComparability{}, fmt.Errorf("right observation: %w", err)
	}
	if left.Status != EvidenceObserved || right.Status != EvidenceObserved {
		return SupplyComparability{Status: SupplyInsufficientData, Reason: "both supply observations must be observed"}, nil
	}
	if strings.TrimSpace(leftAssetID) == "" || strings.TrimSpace(rightAssetID) == "" {
		return SupplyComparability{Status: SupplyInsufficientData, Reason: "canonical asset identity is required"}, nil
	}
	if leftAssetID != rightAssetID {
		return SupplyComparability{Status: SupplyNotComparable, Reason: "observations belong to different canonical assets"}, nil
	}
	if left.Metric != right.Metric {
		return SupplyComparability{Status: SupplyNotComparable, Reason: "supply metrics differ"}, nil
	}
	if left.Unit != right.Unit {
		return SupplyComparability{Status: SupplyNotComparable, Reason: "supply units differ"}, nil
	}
	if left.Definition != right.Definition {
		return SupplyComparability{Status: SupplyNotComparable, Reason: "source metric definitions differ"}, nil
	}

	leftTimes := []time.Time{left.Provenance.ObservedAt, left.Provenance.RetrievedAt}
	rightTimes := []time.Time{right.Provenance.ObservedAt, right.Provenance.RetrievedAt}
	for _, observed := range []time.Time{leftTimes[0], rightTimes[0]} {
		if observed.After(policy.AsOf) {
			return SupplyComparability{Status: SupplyNotComparable, Reason: "source observation timestamp is after as_of"}, nil
		}
		if policy.AsOf.Sub(observed) > policy.MaxObservationAge {
			return SupplyComparability{Status: SupplyInsufficientData, Reason: "source observation exceeds maximum age"}, nil
		}
	}
	for _, retrieved := range []time.Time{leftTimes[1], rightTimes[1]} {
		if retrieved.After(policy.AsOf) {
			return SupplyComparability{Status: SupplyNotComparable, Reason: "retrieval timestamp is after as_of"}, nil
		}
		if policy.AsOf.Sub(retrieved) > policy.MaxRetrievalAge {
			return SupplyComparability{Status: SupplyInsufficientData, Reason: "local retrieval exceeds maximum age"}, nil
		}
	}
	if durationBetween(leftTimes[0], rightTimes[0]) > policy.MaxObservationSkew {
		return SupplyComparability{Status: SupplyNotComparable, Reason: "source observation timestamps exceed allowed skew"}, nil
	}
	return SupplyComparability{Status: SupplyComparable, Reason: "same asset, metric, unit, definition, and acceptable observation context"}, nil
}

func durationBetween(a, b time.Time) time.Duration {
	if a.After(b) {
		return a.Sub(b)
	}
	return b.Sub(a)
}
