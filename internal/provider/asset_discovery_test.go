package provider

import (
	"context"
	"testing"

	"github.com/Fatih918/crypto-tools/internal/asset"
)

func validAssetDiscoveryRequest() AssetDiscoveryRequest {
	return AssetDiscoveryRequest{Query: "bit", ChainID: "eip155:1", Limit: 10}
}

func validAssetCandidate(externalID string) AssetCandidate {
	return AssetCandidate{
		ExternalID: externalID, Kind: asset.KindToken, Name: "Example", Symbol: "EX",
		ChainID: "eip155:1", ContractAddress: "0xAbCd",
	}
}

func TestAssetDiscoveryRequestValidate(t *testing.T) {
	tests := []struct {
		name    string
		edit    func(*AssetDiscoveryRequest)
		wantErr bool
	}{
		{name: "valid", edit: func(*AssetDiscoveryRequest) {}},
		{name: "invalid page size", edit: func(r *AssetDiscoveryRequest) { r.Limit = MaxPageSize + 1 }, wantErr: true},
		{name: "query too long", edit: func(r *AssetDiscoveryRequest) { r.Query = string(make([]byte, MaxAssetDiscoveryQueryLength+1)) }, wantErr: true},
		{name: "query surrounding whitespace", edit: func(r *AssetDiscoveryRequest) { r.Query = " btc " }, wantErr: true},
		{name: "chain surrounding whitespace", edit: func(r *AssetDiscoveryRequest) { r.ChainID = " eip155:1" }, wantErr: true},
		{name: "cursor too large", edit: func(r *AssetDiscoveryRequest) { r.Cursor = string(make([]byte, MaxAssetDiscoveryCursorLength+1)) }, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			request := validAssetDiscoveryRequest()
			tt.edit(&request)
			if err := request.Validate(); (err != nil) != tt.wantErr {
				t.Fatalf("Validate() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

func TestValidateAssetDiscoveryPage(t *testing.T) {
	request := validAssetDiscoveryRequest()
	tests := []struct {
		name    string
		page    Page[AssetCandidate]
		wantErr bool
	}{
		{name: "valid page", page: Page[AssetCandidate]{Items: []AssetCandidate{validAssetCandidate("provider-1")}}},
		{name: "invalid candidate", page: Page[AssetCandidate]{Items: []AssetCandidate{{ExternalID: "x"}}}, wantErr: true},
		{name: "oversized external id", page: Page[AssetCandidate]{Items: []AssetCandidate{func() AssetCandidate {
			c := validAssetCandidate("x")
			c.ExternalID = string(make([]byte, MaxAssetExternalIDLength+1))
			return c
		}()}}, wantErr: true},
		{name: "duplicate external ids", page: Page[AssetCandidate]{Items: []AssetCandidate{validAssetCandidate("same"), validAssetCandidate("same")}}, wantErr: true},
		{name: "too many results", page: Page[AssetCandidate]{Items: makeCandidates(request.Limit + 1)}, wantErr: true},
		{name: "missing next cursor", page: Page[AssetCandidate]{HasMore: true}, wantErr: true},
		{name: "unexpected next cursor", page: Page[AssetCandidate]{NextCursor: "next"}, wantErr: true},
		{name: "next cursor too large", page: Page[AssetCandidate]{HasMore: true, NextCursor: string(make([]byte, MaxAssetDiscoveryCursorLength+1))}, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidateAssetDiscoveryPage(request, tt.page)
			if (err != nil) != tt.wantErr {
				t.Fatalf("ValidateAssetDiscoveryPage() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

func makeCandidates(count int) []AssetCandidate {
	items := make([]AssetCandidate, count)
	for i := range items {
		items[i] = validAssetCandidate(string(rune('a' + i)))
	}
	return items
}

func TestAssetCandidateDoesNotNormalizeChainSpecificAddress(t *testing.T) {
	candidate := validAssetCandidate("provider-1")
	if err := candidate.Validate(); err != nil {
		t.Fatal(err)
	}
	if candidate.ContractAddress != "0xAbCd" {
		t.Fatalf("contract address = %q, want preserved normalized value", candidate.ContractAddress)
	}
}

type assetDiscoveryTestAdapter struct {
	descriptor Descriptor
}

func (a *assetDiscoveryTestAdapter) Descriptor() Descriptor { return a.descriptor }
func (a *assetDiscoveryTestAdapter) HealthCheck(context.Context) error {
	return nil
}
func (a *assetDiscoveryTestAdapter) Close() error { return nil }
func (a *assetDiscoveryTestAdapter) DiscoverAssets(context.Context, AssetDiscoveryRequest) (Page[AssetCandidate], error) {
	return Page[AssetCandidate]{Items: []AssetCandidate{validAssetCandidate("provider-1")}}, nil
}

func TestValidateAssetDiscoveryAdapterRequiresAdvertisedCapability(t *testing.T) {
	tests := []struct {
		name         string
		capabilities []Capability
		wantErr      bool
	}{
		{name: "advertised", capabilities: []Capability{CapabilityAssetDiscovery}},
		{name: "not advertised", capabilities: []Capability{CapabilityHistoricalCandles}, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			adapter := &assetDiscoveryTestAdapter{descriptor: Descriptor{
				ID: "test-provider", Name: "Test Provider", Version: "1.0.0",
				Capabilities: tt.capabilities,
			}}
			err := ValidateAssetDiscoveryAdapter(adapter)
			if (err != nil) != tt.wantErr {
				t.Fatalf("ValidateAssetDiscoveryAdapter() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

func TestAssetDiscoveryAdapterReturnsBoundedNormalizedPage(t *testing.T) {
	adapter := &assetDiscoveryTestAdapter{descriptor: Descriptor{
		ID: "test-provider", Name: "Test Provider", Version: "1.0.0",
		Capabilities: []Capability{CapabilityAssetDiscovery},
	}}
	request := validAssetDiscoveryRequest()
	page, err := adapter.DiscoverAssets(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	if err := ValidateAssetDiscoveryPage(request, page); err != nil {
		t.Fatalf("ValidateAssetDiscoveryPage() error = %v", err)
	}
}
