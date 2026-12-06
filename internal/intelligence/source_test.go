package intelligence

import (
	"testing"
	"time"
)

func TestSourceDescriptorValidate(t *testing.T) {
	source := SourceDescriptor{ID: "provider-a", Name: "Provider A", Capabilities: []SourceCapability{CapabilityMarketLiquidity, CapabilityTokenomics}}
	if err := source.Validate(); err != nil {
		t.Fatalf("Validate() error = %v", err)
	}
}

func TestSourceDescriptorRejectsUnknownAndDuplicateCapabilities(t *testing.T) {
	for _, capabilities := range [][]SourceCapability{
		{"magic_data"},
		{CapabilityTokenomics, CapabilityTokenomics},
	} {
		source := SourceDescriptor{ID: "provider-a", Name: "Provider A", Capabilities: capabilities}
		if err := source.Validate(); err == nil {
			t.Fatalf("Validate() error = nil for capabilities %v", capabilities)
		}
	}
}

func TestCapabilityDeclarationRequiresUnsupportedReason(t *testing.T) {
	declaration := CapabilityDeclaration{Capability: CapabilityContractMetadata, Status: CapabilityUnsupported}
	if err := declaration.Validate(); err == nil {
		t.Fatal("Validate() error = nil, want unsupported reason")
	}
}

func TestCapabilityDeclarationSupportedHasNoFailureReason(t *testing.T) {
	declaration := CapabilityDeclaration{Capability: CapabilityMarketLiquidity, Status: CapabilitySupported, Reason: "not available"}
	if err := declaration.Validate(); err == nil {
		t.Fatal("Validate() error = nil, want no reason for supported capability")
	}
}

func TestSourceProvenanceKeepsObservationAndRetrievalTimesDistinct(t *testing.T) {
	observed := time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)
	retrieved := observed.Add(2 * time.Minute)
	provenance := SourceProvenance{SourceID: "provider-a", Reference: "snapshot-1", ObservedAt: observed, RetrievedAt: retrieved}
	if err := provenance.Validate(); err != nil {
		t.Fatalf("Validate() error = %v", err)
	}
	provenance.RetrievedAt = observed.Add(-time.Second)
	if err := provenance.Validate(); err == nil {
		t.Fatal("Validate() error = nil, want retrieval-before-observation rejection")
	}
}

func TestSourceProvenanceRequiresStableReference(t *testing.T) {
	provenance := SourceProvenance{SourceID: "provider-a", ObservedAt: time.Now().UTC(), RetrievedAt: time.Now().UTC()}
	if err := provenance.Validate(); err == nil {
		t.Fatal("Validate() error = nil, want reference requirement")
	}
}
