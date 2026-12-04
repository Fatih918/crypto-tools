package marketdata

import (\n\t"net/http"\n\t"net/http/httptest"\n\t"strings"\n\t"testing"\n)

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


func TestScannerHandlerUnavailableWithoutDatabase(t *testing.T) {
	handler := NewScannerHandler(nil)
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest("GET", "/api/v1/market/scanner", nil))
	if recorder.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusServiceUnavailable)
	}
	if !strings.Contains(recorder.Body.String(), "market_scanner_unavailable") {
		t.Fatalf("unexpected response: %s", recorder.Body.String())
	}
}
