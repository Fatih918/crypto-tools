package provider

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/Fatih918/crypto-tools/internal/asset"
)

const (
	MaxAssetDiscoveryQueryLength  = 256
	MaxAssetDiscoveryCursorLength = 4096
	MaxAssetExternalIDLength      = 512
	MaxAssetNameLength            = 256
	MaxAssetSymbolLength          = 64
)

// AssetDiscoveryRequest is provider-neutral. Cursor is opaque and interpreted
// only by the provider adapter.
type AssetDiscoveryRequest struct {
	Query   string
	ChainID string
	Cursor  string
	Limit   int
}

func (r AssetDiscoveryRequest) Validate() error {
	if err := (PageRequest{Cursor: r.Cursor, Limit: r.Limit}).Validate(); err != nil {
		return err
	}
	if !utf8.ValidString(r.Query) || utf8.RuneCountInString(r.Query) > MaxAssetDiscoveryQueryLength {
		return fmt.Errorf("asset discovery query must be valid UTF-8 and at most %d characters", MaxAssetDiscoveryQueryLength)
	}
	if !utf8.ValidString(r.Cursor) || len(r.Cursor) > MaxAssetDiscoveryCursorLength {
		return fmt.Errorf("asset discovery cursor must be valid UTF-8 and at most %d bytes", MaxAssetDiscoveryCursorLength)
	}
	if strings.TrimSpace(r.Query) != r.Query {
		return errors.New("asset discovery query must not contain surrounding whitespace")
	}
	if strings.TrimSpace(r.ChainID) != r.ChainID {
		return errors.New("asset discovery chain id must not contain surrounding whitespace")
	}
	return nil
}

// AssetCandidate is normalized provider data, not a canonical Asset record.
// ExternalID is unique only within ProviderID's namespace.
type AssetCandidate struct {
	ExternalID      string
	Kind            asset.Kind
	Name            string
	Symbol          string
	ChainID         string
	ContractAddress string
	Decimals        *int16
}

func (c AssetCandidate) Validate() error {
	if strings.TrimSpace(c.ExternalID) == "" || strings.TrimSpace(c.ExternalID) != c.ExternalID {
		return errors.New("asset candidate external id is required and must be trimmed")
	}
	if utf8.RuneCountInString(c.Name) > MaxAssetNameLength || utf8.RuneCountInString(c.Symbol) > MaxAssetSymbolLength {
		return errors.New("asset candidate name or symbol exceeds the allowed length")
	}
	if len(c.ExternalID) > MaxAssetExternalIDLength {
		return fmt.Errorf("asset candidate external id exceeds %d bytes", MaxAssetExternalIDLength)
	}
	canonical := asset.Asset{
		ID:              "provider-candidate",
		Kind:            string(c.Kind),
		Name:            c.Name,
		Symbol:          c.Symbol,
		ChainID:         c.ChainID,
		ContractAddress: c.ContractAddress,
		Decimals:        c.Decimals,
	}
	if err := canonical.Validate(); err != nil {
		return fmt.Errorf("invalid asset candidate: %w", err)
	}
	if c.ChainID != strings.TrimSpace(c.ChainID) || c.ContractAddress != strings.TrimSpace(c.ContractAddress) {
		return errors.New("asset candidate chain id and contract address must be trimmed")
	}
	return nil
}

// AssetDiscoveryAdapter is implemented only by providers advertising
// CapabilityAssetDiscovery in their descriptor.
type AssetDiscoveryAdapter interface {
	Adapter
	DiscoverAssets(context.Context, AssetDiscoveryRequest) (Page[AssetCandidate], error)
}

// ValidateAssetDiscoveryPage checks response bounds and normalized candidate
// integrity before application code consumes provider data.
func ValidateAssetDiscoveryPage(request AssetDiscoveryRequest, page Page[AssetCandidate]) error {
	if err := request.Validate(); err != nil {
		return fmt.Errorf("invalid asset discovery request: %w", err)
	}
	if err := page.Validate(); err != nil {
		return fmt.Errorf("invalid asset discovery page: %w", err)
	}
	if len(page.NextCursor) > MaxAssetDiscoveryCursorLength || !utf8.ValidString(page.NextCursor) {
		return fmt.Errorf("asset discovery next cursor must be valid UTF-8 and at most %d bytes", MaxAssetDiscoveryCursorLength)
	}
	if len(page.Items) > request.Limit {
		return fmt.Errorf("asset discovery page contains %d items; limit is %d", len(page.Items), request.Limit)
	}
	seen := make(map[string]struct{}, len(page.Items))
	for i, candidate := range page.Items {
		if err := candidate.Validate(); err != nil {
			return fmt.Errorf("asset discovery item %d: %w", i, err)
		}
		if _, exists := seen[candidate.ExternalID]; exists {
			return fmt.Errorf("asset discovery page contains duplicate external id %q", candidate.ExternalID)
		}
		seen[candidate.ExternalID] = struct{}{}
	}
	return nil
}

// ValidateAssetDiscoveryAdapter verifies that an adapter explicitly advertises
// the capability required by its discovery interface.
func ValidateAssetDiscoveryAdapter(adapter AssetDiscoveryAdapter) error {
	if adapter == nil {
		return errors.New("asset discovery adapter is required")
	}
	descriptor := adapter.Descriptor()
	if err := descriptor.Validate(); err != nil {
		return fmt.Errorf("invalid provider descriptor: %w", err)
	}
	for _, capability := range descriptor.Capabilities {
		if capability == CapabilityAssetDiscovery {
			return nil
		}
	}
	return fmt.Errorf("%w: provider %q does not advertise %q", ErrUnsupportedCapability, descriptor.ID, CapabilityAssetDiscovery)
}
