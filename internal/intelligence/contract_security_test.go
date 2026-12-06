package intelligence

import (
	"testing"
	"time"
)

func validContractReport() ContractSecurityReport {
	observed := time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)
	return ContractSecurityReport{
		AssetID:     "asset-1",
		Contract:    ContractReference{ChainFamily: "eip155", ChainID: "1", Address: "0x1111111111111111111111111111111111111111"},
		GeneratedAt: observed.Add(time.Minute),
		Checks: []ContractCheck{{
			Key: ContractSourceCodeVerified, Status: EvidenceObserved, Value: "true",
			Provenance: SourceProvenance{SourceID: "explorer-a", Reference: "contract/0x1111", ObservedAt: observed, RetrievedAt: observed.Add(time.Second)},
		}},
	}
}

func TestContractSecurityReportValidate(t *testing.T) {
	if err := validContractReport().Validate(); err != nil {
		t.Fatalf("Validate() error = %v", err)
	}
}

func TestContractReferenceValidatesEVMAddressWithoutRewritingIt(t *testing.T) {
	ref := validContractReport().Contract
	original := ref.Address
	if err := ref.Validate(); err != nil {
		t.Fatalf("Validate() error = %v", err)
	}
	if ref.Address != original {
		t.Fatalf("address mutated: got %q want %q", ref.Address, original)
	}
	ref.Address = "0xnot-an-address"
	if err := ref.Validate(); err == nil {
		t.Fatal("Validate() error = nil, want malformed EIP-155 address")
	}
}

func TestContractCheckObservedRequiresBooleanAndProvenance(t *testing.T) {
	check := validContractReport().Checks[0]
	check.Value = "unknown"
	if err := check.Validate(); err == nil {
		t.Fatal("Validate() error = nil, want strict boolean value")
	}
	check = validContractReport().Checks[0]
	check.Provenance.Reference = ""
	if err := check.Validate(); err == nil {
		t.Fatal("Validate() error = nil, want source reference")
	}
}

func TestContractCheckUnavailableRequiresReasonAndNoValue(t *testing.T) {
	check := ContractCheck{Key: ContractIsProxy, Status: EvidenceUnsupported}
	if err := check.Validate(); err == nil {
		t.Fatal("Validate() error = nil, want unsupported reason")
	}
	check.Reason = "source does not expose proxy metadata"
	check.Value = "false"
	if err := check.Validate(); err == nil {
		t.Fatal("Validate() error = nil, want no value for unavailable check")
	}
}

func TestContractReportRejectsDuplicateChecks(t *testing.T) {
	report := validContractReport()
	report.Checks = append(report.Checks, report.Checks[0])
	if err := report.Validate(); err == nil {
		t.Fatal("Validate() error = nil, want duplicate check rejection")
	}
}

func TestContractCheckMapsToSharedEvidence(t *testing.T) {
	check := validContractReport().Checks[0]
	evidence, err := check.ToEvidence("contract-source-verified")
	if err != nil {
		t.Fatalf("ToEvidence() error = %v", err)
	}
	if evidence.Category != "contract" || evidence.Metric != string(ContractSourceCodeVerified) ||
		evidence.Status != EvidenceObserved || evidence.Source != "explorer-a" ||
		evidence.Reference != "contract/0x1111" || evidence.Value != "true" {
		t.Fatalf("unexpected evidence mapping: %+v", evidence)
	}
}

func TestUnsupportedContractCheckMapsWithoutInventingValue(t *testing.T) {
	check := ContractCheck{Key: ContractIsProxy, Status: EvidenceUnsupported, Reason: "chain source unavailable"}
	evidence, err := check.ToEvidence("proxy-check")
	if err != nil {
		t.Fatalf("ToEvidence() error = %v", err)
	}
	if evidence.Status != EvidenceUnsupported || evidence.Value != "" || evidence.Reason == "" {
		t.Fatalf("unexpected unsupported evidence: %+v", evidence)
	}
}
