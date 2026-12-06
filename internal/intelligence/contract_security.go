package intelligence

import (
	"fmt"
	"strings"
	"time"
)

type ContractCheckKey string

const (
	ContractSourceCodeVerified ContractCheckKey = "source_code_verified"
	ContractIsProxy            ContractCheckKey = "is_proxy"
	ContractIsUpgradeable      ContractCheckKey = "is_upgradeable"
	ContractOwnerControlled    ContractCheckKey = "owner_controlled"
	ContractMintFunction       ContractCheckKey = "mint_function_present"
	ContractPauseFunction      ContractCheckKey = "pause_function_present"
	ContractBlacklistFunction  ContractCheckKey = "blacklist_function_present"
	ContractTransferTax        ContractCheckKey = "transfer_tax_present"
)

// ContractReference deliberately preserves the chain-native address. Address
// normalization/checksum rules belong to a chain-specific adapter.
type ContractReference struct {
	ChainFamily string
	ChainID     string
	Address     string
}

func (r ContractReference) Validate() error {
	if strings.TrimSpace(r.ChainFamily) == "" || strings.TrimSpace(r.ChainID) == "" || strings.TrimSpace(r.Address) == "" {
		return fmt.Errorf("%w: chain family, chain id, and contract address are required", ErrInvalidContractReport)
	}
	if strings.EqualFold(r.ChainFamily, "eip155") {
		if len(r.Address) != 42 || !strings.HasPrefix(r.Address, "0x") {
			return fmt.Errorf("%w: EIP-155 contract address must be 20-byte hexadecimal", ErrInvalidContractReport)
		}
		for _, char := range r.Address[2:] {
			if !isHex(char) {
				return fmt.Errorf("%w: EIP-155 contract address contains non-hexadecimal characters", ErrInvalidContractReport)
			}
		}
	}
	return nil
}

// ContractCheck is a normalized, source-backed contract signal. Boolean
// observations are encoded as the exact strings "true" or "false" so unknown
// and unavailable states can never collapse into a Go zero value.
type ContractCheck struct {
	Key        ContractCheckKey
	Status     EvidenceStatus
	Value      string
	Provenance SourceProvenance
	Reason     string
}

func (c ContractCheck) Validate() error {
	if !knownContractCheck(c.Key) {
		return fmt.Errorf("%w: unknown contract check %q", ErrInvalidContractReport, c.Key)
	}
	switch c.Status {
	case EvidenceObserved:
		if c.Value != "true" && c.Value != "false" {
			return fmt.Errorf("%w: observed contract check value must be true or false", ErrInvalidContractReport)
		}
		if strings.TrimSpace(c.Reason) != "" {
			return fmt.Errorf("%w: observed contract check must not include a reason", ErrInvalidContractReport)
		}
		if err := c.Provenance.Validate(); err != nil {
			return fmt.Errorf("%w: %v", ErrInvalidContractReport, err)
		}
	case EvidenceMissing, EvidenceStale, EvidenceUnsupported, EvidenceConflicted:
		if strings.TrimSpace(c.Reason) == "" {
			return fmt.Errorf("%w: unavailable contract check requires a reason", ErrInvalidContractReport)
		}
		if c.Value != "" {
			return fmt.Errorf("%w: unavailable contract check must not include a value", ErrInvalidContractReport)
		}
	default:
		return fmt.Errorf("%w: unknown contract check status %q", ErrInvalidContractReport, c.Status)
	}
	return nil
}

// ToEvidence converts a validated contract signal into the shared assessment
// evidence contract. The caller supplies the assessment-scoped stable ID.
func (c ContractCheck) ToEvidence(id string) (Evidence, error) {
	if strings.TrimSpace(id) == "" {
		return Evidence{}, fmt.Errorf("%w: evidence id is required", ErrInvalidContractReport)
	}
	if err := c.Validate(); err != nil {
		return Evidence{}, err
	}
	evidence := Evidence{
		ID:       id,
		Category: "contract",
		Metric:   string(c.Key),
		Status:   c.Status,
		Value:    c.Value,
		Reason:   c.Reason,
	}
	if c.Status == EvidenceObserved {
		evidence.Source = c.Provenance.SourceID
		evidence.Reference = c.Provenance.Reference
		evidence.ObservedAt = c.Provenance.ObservedAt
	}
	return evidence, nil
}

type ContractSecurityReport struct {
	AssetID     string
	Contract    ContractReference
	GeneratedAt time.Time
	Checks      []ContractCheck
}

var ErrInvalidContractReport = fmt.Errorf("invalid contract security report")

func (r ContractSecurityReport) Validate() error {
	if strings.TrimSpace(r.AssetID) == "" || r.GeneratedAt.IsZero() {
		return fmt.Errorf("%w: asset id and generated_at are required", ErrInvalidContractReport)
	}
	if err := r.Contract.Validate(); err != nil {
		return err
	}
	seen := make(map[ContractCheckKey]struct{}, len(r.Checks))
	for _, check := range r.Checks {
		if err := check.Validate(); err != nil {
			return err
		}
		if _, exists := seen[check.Key]; exists {
			return fmt.Errorf("%w: duplicate contract check %q", ErrInvalidContractReport, check.Key)
		}
		seen[check.Key] = struct{}{}
	}
	return nil
}

func knownContractCheck(key ContractCheckKey) bool {
	switch key {
	case ContractSourceCodeVerified, ContractIsProxy, ContractIsUpgradeable,
		ContractOwnerControlled, ContractMintFunction, ContractPauseFunction,
		ContractBlacklistFunction, ContractTransferTax:
		return true
	default:
		return false
	}
}

func isHex(char rune) bool {
	return char >= '0' && char <= '9' || char >= 'a' && char <= 'f' || char >= 'A' && char <= 'F'
}
