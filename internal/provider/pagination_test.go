package provider

import "testing"

func TestPageRequestValidate(t *testing.T) {
	tests := []struct {
		name    string
		request PageRequest
		wantErr bool
	}{
		{name: "minimum", request: PageRequest{Limit: 1}},
		{name: "default", request: PageRequest{Limit: DefaultPageSize}},
		{name: "maximum", request: PageRequest{Limit: MaxPageSize}},
		{name: "zero", request: PageRequest{Limit: 0}, wantErr: true},
		{name: "negative", request: PageRequest{Limit: -1}, wantErr: true},
		{name: "too large", request: PageRequest{Limit: MaxPageSize + 1}, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.request.Validate()
			if (err != nil) != tt.wantErr {
				t.Fatalf("Validate() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

func TestPageValidate(t *testing.T) {
	tests := []struct {
		name    string
		page    Page[string]
		wantErr bool
	}{
		{name: "final page", page: Page[string]{Items: []string{"a"}}},
		{name: "next page", page: Page[string]{Items: []string{"a"}, NextCursor: "opaque-token", HasMore: true}},
		{name: "empty page with continuation", page: Page[string]{NextCursor: "opaque-token", HasMore: true}},
		{name: "missing continuation cursor", page: Page[string]{HasMore: true}, wantErr: true},
		{name: "cursor on final page", page: Page[string]{NextCursor: "unexpected"}, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.page.Validate()
			if (err != nil) != tt.wantErr {
				t.Fatalf("Validate() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

func TestPageSupportsTypedItems(t *testing.T) {
	type candle struct {
		Close float64
	}
	page := Page[candle]{
		Items:      []candle{{Close: 12.5}},
		NextCursor: "next",
		HasMore:    true,
	}
	if err := page.Validate(); err != nil {
		t.Fatalf("Validate() error = %v", err)
	}
	if got := page.Items[0].Close; got != 12.5 {
		t.Fatalf("item close = %v, want 12.5", got)
	}
}
