package intelligence

import (
	"errors"
	"fmt"
	"math/big"
	"regexp"
	"strings"
)

type SupplyMetric string

const (
	SupplyCirculating SupplyMetric = "circulating"
	SupplyTotal       SupplyMetric = "total"
	SupplyMax         SupplyMetric = "max"
)

var (
	ErrInvalidTokenomics = errors.New("invalid tokenomics observation")
	plainDecimalPattern = regexp.MustCompile(`^(0|[1-9][0-9]*)(\\.[0-9]+)?$`)
)

// SupplyObservation is one normalized supply figure. Definition identifies
// the source's meaning (for example, circulating supply excluding locked
// allocations); values are decimal token quantities, never floating point.
type SupplyObservation struct {
	Metric     SupplyMetric
	Status     EvidenceStatus
	Value      string
	Unit       string
	Definition string
	Provenance SourceProvenance
	Reason     string
}

// TokenomicsSnapshot groups supply observations for one canonical asset.
// It deliberately does not infer ratios or compare values whose definitions
// may not be semantically equivalent.
type TokenomicsSnapshot struct {
	AssetID     string
	Circulating SupplyObservation
	Total       SupplyObservation
	Max         SupplyObservation
}

func (s TokenomicsSnapshot) Validate() error {
	if strings.TrimSpace(s.AssetID) == "" {
		return fmt.Errorf("%w: asset id is required", ErrInvalidTokenomics)
	}
	observations := []struct {
		expected SupplyMetric
		value    SupplyObservation
	}{
		{SupplyCirculating, s.Circulating},
		{SupplyTotal, s.Total},
		{SupplyMax, s.Max},
	}
	for _, item := range observations {
		if err := item.value.validate(item.expected); err != nil {
			return err
		}
	}
	return nil
}

func (o SupplyObservation) validate(expected SupplyMetric) error {
	if o.Metric != expected {
		return fmt.Errorf("%w: expected %q metric, got %q", ErrInvalidTokenomics, expected, o.Metric)
	}
	switch o.Status {
	case EvidenceObserved:
		if strings.TrimSpace(o.Value) == "" || strings.TrimSpace(o.Unit) == "" ||
			strings.TrimSpace(o.Definition) == "" || strings.TrimSpace(o.Reason) != "" {
			return fmt.Errorf("%w: observed %s supply requires value, unit, definition, and no reason", ErrInvalidTokenomics, expected)
		}
		if !plainDecimalPattern.MatchString(o.Value) {
			return fmt.Errorf("%w: %s supply must be a non-negative plain decimal", ErrInvalidTokenomics, expected)
		}
		if _, ok := new(big.Rat).SetString(o.Value); !ok {
			return fmt.Errorf("%w: %s supply is not a valid decimal", ErrInvalidTokenomics, expected)
		}
		if err := o.Provenance.Validate(); err != nil {
			return fmt.Errorf("%w: %s supply provenance: %v", ErrInvalidTokenomics, expected, err)
		}
	case EvidenceMissing, EvidenceStale, EvidenceUnsupported, EvidenceConflicted:
		if strings.TrimSpace(o.Reason) == "" {
			return fmt.Errorf("%w: unavailable %s supply requires a reason", ErrInvalidTokenomics, expected)
		}
		if o.Value != "" || o.Unit != "" || o.Definition != "" ||
			o.Provenance != (SourceProvenance{}) {
			return fmt.Errorf("%w: unavailable %s supply must not carry an observed value or provenance", ErrInvalidTokenomics, expected)
		}
	default:
		return fmt.Errorf("%w: unknown %s supply status %q", ErrInvalidTokenomics, expected, o.Status)
	}
	return nil
}
