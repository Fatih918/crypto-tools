package provider

import (
	"context"
	"testing"
)

func validInstrumentRequest() InstrumentDiscoveryRequest {
	return InstrumentDiscoveryRequest{VenueCode: "example", MarketType: InstrumentMarketSpot, Limit: 20}
}

func validInstrumentCandidate(id string) InstrumentCandidate {
	return InstrumentCandidate{
		ExternalID: id, VenueCode: "example", VenueSymbol: "BTCUSDT",
		MarketType: InstrumentMarketSpot, Status: InstrumentStatusActive,
		BaseExternalID: "btc", QuoteExternalID: "usdt", PriceTick: "0.01", QuantityStep: "0.0001",
	}
}

func TestInstrumentDiscoveryRequestValidate(t *testing.T) {
	tests := []struct {
		name    string
		edit    func(*InstrumentDiscoveryRequest)
		wantErr bool
	}{
		{name: "valid", edit: func(*InstrumentDiscoveryRequest) {}},
		{name: "invalid market type", edit: func(r *InstrumentDiscoveryRequest) { r.MarketType = "options" }, wantErr: true},
		{name: "oversized venue", edit: func(r *InstrumentDiscoveryRequest) { r.VenueCode = string(make([]byte, MaxVenueCodeLength+1)) }, wantErr: true},
		{name: "whitespace query", edit: func(r *InstrumentDiscoveryRequest) { r.Query = " BTC " }, wantErr: true},
		{name: "invalid page limit", edit: func(r *InstrumentDiscoveryRequest) { r.Limit = MaxPageSize + 1 }, wantErr: true},
		{name: "oversized cursor", edit: func(r *InstrumentDiscoveryRequest) { r.Cursor = string(make([]byte, MaxAssetDiscoveryCursorLength+1)) }, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			request := validInstrumentRequest()
			tt.edit(&request)
			if err := request.Validate(); (err != nil) != tt.wantErr {
				t.Fatalf("Validate() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

func TestInstrumentCandidateValidate(t *testing.T) {
	tests := []struct {
		name    string
		edit    func(*InstrumentCandidate)
		wantErr bool
	}{
		{name: "valid", edit: func(*InstrumentCandidate) {}},
		{name: "same base and quote", edit: func(c *InstrumentCandidate) { c.QuoteExternalID = c.BaseExternalID }, wantErr: true},
		{name: "unsupported market", edit: func(c *InstrumentCandidate) { c.MarketType = "options" }, wantErr: true},
		{name: "unsupported status", edit: func(c *InstrumentCandidate) { c.Status = "paused" }, wantErr: true},
		{name: "zero tick", edit: func(c *InstrumentCandidate) { c.PriceTick = "0" }, wantErr: true},
		{name: "negative quantity step", edit: func(c *InstrumentCandidate) { c.QuantityStep = "-0.1" }, wantErr: true},
		{name: "invalid decimal", edit: func(c *InstrumentCandidate) { c.PriceTick = "one" }, wantErr: true},
		{name: "fraction is not decimal notation", edit: func(c *InstrumentCandidate) { c.PriceTick = "1/2" }, wantErr: true},
		{name: "trimmed symbol", edit: func(c *InstrumentCandidate) { c.VenueSymbol = " BTCUSDT " }, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			candidate := validInstrumentCandidate("listing-1")
			tt.edit(&candidate)
			if err := candidate.Validate(); (err != nil) != tt.wantErr {
				t.Fatalf("Validate() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

func TestValidateInstrumentDiscoveryPage(t *testing.T) {
	request := validInstrumentRequest()
	tests := []struct {
		name    string
		page    Page[InstrumentCandidate]
		wantErr bool
	}{
		{name: "valid", page: Page[InstrumentCandidate]{Items: []InstrumentCandidate{validInstrumentCandidate("listing-1")}}},
		{name: "duplicate external IDs", page: Page[InstrumentCandidate]{Items: []InstrumentCandidate{validInstrumentCandidate("same"), validInstrumentCandidate("same")}}, wantErr: true},
		{name: "invalid candidate", page: Page[InstrumentCandidate]{Items: []InstrumentCandidate{{ExternalID: "bad"}}}, wantErr: true},
		{name: "too many items", page: Page[InstrumentCandidate]{Items: makeInstrumentCandidates(request.Limit + 1)}, wantErr: true},
		{name: "missing cursor", page: Page[InstrumentCandidate]{HasMore: true}, wantErr: true},
		{name: "unexpected cursor", page: Page[InstrumentCandidate]{NextCursor: "next"}, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := ValidateInstrumentDiscoveryPage(request, tt.page); (err != nil) != tt.wantErr {
				t.Fatalf("ValidateInstrumentDiscoveryPage() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

func makeInstrumentCandidates(count int) []InstrumentCandidate {
	items := make([]InstrumentCandidate, count)
	for i := range items {
		items[i] = validInstrumentCandidate(string(rune('a' + i)))
	}
	return items
}

type instrumentDiscoveryTestAdapter struct{ descriptor Descriptor }

func (a *instrumentDiscoveryTestAdapter) Descriptor() Descriptor            { return a.descriptor }
func (a *instrumentDiscoveryTestAdapter) HealthCheck(context.Context) error { return nil }
func (a *instrumentDiscoveryTestAdapter) Close() error                      { return nil }
func (a *instrumentDiscoveryTestAdapter) DiscoverInstruments(context.Context, InstrumentDiscoveryRequest) (Page[InstrumentCandidate], error) {
	return Page[InstrumentCandidate]{Items: []InstrumentCandidate{validInstrumentCandidate("listing-1")}}, nil
}

func TestValidateInstrumentDiscoveryAdapterRequiresCapability(t *testing.T) {
	for _, tt := range []struct {
		name       string
		capability Capability
		wantErr    bool
	}{
		{name: "advertised", capability: CapabilityInstrumentDiscovery},
		{name: "not advertised", capability: CapabilityAssetDiscovery, wantErr: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			adapter := &instrumentDiscoveryTestAdapter{descriptor: Descriptor{
				ID: "test-provider", Name: "Test Provider", Version: "1.0.0",
				Capabilities: []Capability{tt.capability},
			}}
			if err := ValidateInstrumentDiscoveryAdapter(adapter); (err != nil) != tt.wantErr {
				t.Fatalf("ValidateInstrumentDiscoveryAdapter() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

func TestInstrumentDiscoveryAdapterReturnsValidatedPage(t *testing.T) {
	adapter := &instrumentDiscoveryTestAdapter{descriptor: Descriptor{
		ID: "test-provider", Name: "Test Provider", Version: "1.0.0",
		Capabilities: []Capability{CapabilityInstrumentDiscovery},
	}}
	request := validInstrumentRequest()
	page, err := adapter.DiscoverInstruments(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	if err := ValidateInstrumentDiscoveryPage(request, page); err != nil {
		t.Fatal(err)
	}
}
