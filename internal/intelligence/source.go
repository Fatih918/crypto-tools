package intelligence

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

type SourceCapability string

const (
	CapabilityContractMetadata SourceCapability = "contract_metadata"
	CapabilityMarketLiquidity  SourceCapability = "market_liquidity"
	CapabilityTokenomics       SourceCapability = "tokenomics"
)

type CapabilityStatus string

const (
	CapabilitySupported   CapabilityStatus = "supported"
	CapabilityUnsupported CapabilityStatus = "unsupported"
)

// SourceDescriptor identifies a data source independently from any asset or
// provider adapter implementation. IDs must be stable across assessments.
type SourceDescriptor struct {
	ID           string
	Name         string
	Capabilities []SourceCapability
}

// CapabilityDeclaration records whether a source can supply a normalized
// intelligence dimension. Unsupported is explicit; absence is not inferred.
type CapabilityDeclaration struct {
	Capability SourceCapability
	Status     CapabilityStatus
	Reason     string
}

var ErrInvalidSourceContract = errors.New("invalid intelligence source contract")

func (s SourceDescriptor) Validate() error {
	if strings.TrimSpace(s.ID) == "" || strings.TrimSpace(s.Name) == "" {
		return fmt.Errorf("%w: source id and name are required", ErrInvalidSourceContract)
	}
	seen := make(map[SourceCapability]struct{}, len(s.Capabilities))
	for _, capability := range s.Capabilities {
		if !knownCapability(capability) {
			return fmt.Errorf("%w: unknown capability %q", ErrInvalidSourceContract, capability)
		}
		if _, exists := seen[capability]; exists {
			return fmt.Errorf("%w: duplicate capability %q", ErrInvalidSourceContract, capability)
		}
		seen[capability] = struct{}{}
	}
	return nil
}

func (d CapabilityDeclaration) Validate() error {
	if !knownCapability(d.Capability) {
		return fmt.Errorf("%w: unknown capability %q", ErrInvalidSourceContract, d.Capability)
	}
	switch d.Status {
	case CapabilitySupported:
		if strings.TrimSpace(d.Reason) != "" {
			return fmt.Errorf("%w: supported capability must not include an unsupported reason", ErrInvalidSourceContract)
		}
	case CapabilityUnsupported:
		if strings.TrimSpace(d.Reason) == "" {
			return fmt.Errorf("%w: unsupported capability requires a reason", ErrInvalidSourceContract)
		}
	default:
		return fmt.Errorf("%w: unknown capability status %q", ErrInvalidSourceContract, d.Status)
	}
	return nil
}

// SourceProvenance records where a normalized observation came from and when
// it was observed and retrieved. ObservedAt is source time; RetrievedAt is
// ingestion time. They must not be conflated.
type SourceProvenance struct {
	SourceID      string
	Reference     string
	ObservedAt    time.Time
	RetrievedAt   time.Time
}

func (p SourceProvenance) Validate() error {
	if strings.TrimSpace(p.SourceID) == "" || strings.TrimSpace(p.Reference) == "" {
		return fmt.Errorf("%w: provenance source id and reference are required", ErrInvalidSourceContract)
	}
	if p.ObservedAt.IsZero() || p.RetrievedAt.IsZero() {
		return fmt.Errorf("%w: provenance observed_at and retrieved_at are required", ErrInvalidSourceContract)
	}
	if p.RetrievedAt.Before(p.ObservedAt) {
		return fmt.Errorf("%w: retrieved_at must not precede observed_at", ErrInvalidSourceContract)
	}
	return nil
}

func knownCapability(capability SourceCapability) bool {
	switch capability {
	case CapabilityContractMetadata, CapabilityMarketLiquidity, CapabilityTokenomics:
		return true
	default:
		return false
	}
}
