package asset

import (
	"errors"
	"fmt"
	"strings"
)

type Kind string

const (
	KindNative Kind = "native"
	KindToken  Kind = "token"
	KindFiat   Kind = "fiat"
	KindOther  Kind = "other"
)

var (
	ErrInvalidAsset             = errors.New("invalid asset")
	ErrProviderIdentityRequired = errors.New("asset without a contract identity requires an explicit provider mapping")
)

// Asset is a canonical economic identity, independent from any venue listing.
type Asset struct {
	ID              string
	Kind            string
	Name            string
	Symbol          string
	ChainID         string
	ContractAddress string
	Decimals        *int16
}

func (a Asset) Validate() error {
	if strings.TrimSpace(a.ID) == "" || strings.TrimSpace(a.Name) == "" || strings.TrimSpace(a.Symbol) == "" {
		return fmt.Errorf("%w: id, name, and symbol are required", ErrInvalidAsset)
	}
	switch Kind(a.Kind) {
	case KindNative, KindToken, KindFiat, KindOther:
	default:
		return fmt.Errorf("%w: kind must be native, token, fiat, or other", ErrInvalidAsset)
	}
	if (strings.TrimSpace(a.ChainID) == "") != (strings.TrimSpace(a.ContractAddress) == "") {
		return fmt.Errorf("%w: chain id and contract address must be supplied together", ErrInvalidAsset)
	}
	if a.Decimals != nil && *a.Decimals < 0 {
		return fmt.Errorf("%w: decimals must not be negative", ErrInvalidAsset)
	}
	return nil
}

type IdentityKind string

const (
	IdentityContract IdentityKind = "contract"
	IdentityProvider IdentityKind = "provider"
)

// Identity is comparable and can be used as a map key. ContractAddress must
// already be normalized according to its chain; this package deliberately does
// not lowercase addresses because some chains use case-sensitive encodings.
type Identity struct {
	Kind            IdentityKind
	ChainID         string
	ContractAddress string
	ProviderID      string
	ExternalID      string
}

func ContractIdentity(chainID, normalizedAddress string) (Identity, error) {
	if strings.TrimSpace(chainID) == "" || strings.TrimSpace(normalizedAddress) == "" || chainID != strings.TrimSpace(chainID) || normalizedAddress != strings.TrimSpace(normalizedAddress) {
		return Identity{}, errors.New("chain id and normalized contract address are required")
	}
	return Identity{
		Kind: IdentityContract, ChainID: chainID, ContractAddress: normalizedAddress,
	}, nil
}

func ProviderIdentity(providerID, externalID string) (Identity, error) {
	if strings.TrimSpace(providerID) == "" || strings.TrimSpace(externalID) == "" || providerID != strings.TrimSpace(providerID) || externalID != strings.TrimSpace(externalID) {
		return Identity{}, errors.New("provider id and external asset id are required")
	}
	return Identity{
		Kind: IdentityProvider, ProviderID: providerID, ExternalID: externalID,
	}, nil
}

// IdentityFor returns a contract identity when one is present. Ticker symbols
// are never used as identity; assets without contracts must be resolved through
// an explicit provider mapping.
func IdentityFor(a Asset) (Identity, error) {
	if err := a.Validate(); err != nil {
		return Identity{}, err
	}
	if a.ChainID == "" || a.ContractAddress == "" {
		return Identity{}, ErrProviderIdentityRequired
	}
	return ContractIdentity(a.ChainID, a.ContractAddress)
}
