package marketdata

import "testing"

func TestScannerQueryValidate(t *testing.T) {
	tests := []struct {
		name    string
		query   ScannerQuery
		wantErr bool
	}{
		{name: "defaults", query: ScannerQuery{}},
		{name: "valid filters", query: ScannerQuery{AssetKind: "token", MarketType: "spot", Status: "active", ProviderID: "provider", Timeframe: "1h"}},
		{name: "invalid kind", query: ScannerQuery{AssetKind: "coin"}, wantErr: true},
		{name: "invalid market type", query: ScannerQuery{MarketType: "options"}, wantErr: true},
		{name: "invalid status", query: ScannerQuery{Status: "paused"}, wantErr: true},
		{name: "provider without timeframe", query: ScannerQuery{ProviderID: "provider"}, wantErr: true},
		{name: "oversized limit", query: ScannerQuery{Limit: MaxScannerLimit + 1}, wantErr: true},
		{name: "whitespace query", query: ScannerQuery{Query: " BTC "}, wantErr: true},
		{name: "invalid cursor", query: ScannerQuery{Cursor: "not-a-cursor"}, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := tt.query.Validate(); (err != nil) != tt.wantErr {
				t.Fatalf("Validate() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

func TestScannerCursorRoundTrip(t *testing.T) {
	const id = "12345678-1234-1234-1234-123456789abc"
	cursor := encodeScannerCursor(id)
	got, err := decodeScannerCursor(cursor)
	if err != nil {
		t.Fatal(err)
	}
	if got != id {
		t.Fatalf("decoded cursor = %q, want %q", got, id)
	}
}
