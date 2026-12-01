package marketdata

import (
	"testing"
	"time"
)

func TestValidateCandle(t *testing.T) {
	base := Candle{
		ID: "candle-id", InstrumentID: "instrument-id", ProviderID: "provider",
		Timeframe: "1m", IntervalSeconds: 60,
		OpenTime: time.Unix(60, 0).UTC(), CloseTime: time.Unix(120, 0).UTC(),
		Open: "10", High: "12", Low: "9", Close: "11", Volume: "100",
		QualityStatus: "valid",
	}
	tests := []struct {
		name    string
		edit    func(*Candle)
		wantErr bool
	}{
		{name: "valid", edit: func(*Candle) {}},
		{name: "missing provider", edit: func(c *Candle) { c.ProviderID = "" }, wantErr: true},
		{name: "non-positive interval", edit: func(c *Candle) { c.IntervalSeconds = 0 }, wantErr: true},
		{name: "close after interval", edit: func(c *Candle) { c.CloseTime = c.OpenTime.Add(61 * time.Second) }, wantErr: true},
		{name: "missing close", edit: func(c *Candle) { c.Close = "" }, wantErr: true},
		{name: "unknown quality", edit: func(c *Candle) { c.QualityStatus = "unknown" }, wantErr: true},
		{name: "invalid hash length", edit: func(c *Candle) { c.SourcePayloadHash = []byte("short") }, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			candle := base
			tt.edit(&candle)
			err := ValidateCandle(candle)
			if (err != nil) != tt.wantErr {
				t.Fatalf("ValidateCandle() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

func TestValidateAsset(t *testing.T) {
	tests := []struct {
		name    string
		asset   Asset
		wantErr bool
	}{
		{name: "valid token", asset: Asset{ID: "asset", Kind: "token", Name: "Example", Symbol: "EX", ChainID: "chain", ContractAddress: "0xabc"}},
		{name: "missing identity", asset: Asset{Kind: "token", Name: "Example", Symbol: "EX"}, wantErr: true},
		{name: "unknown kind", asset: Asset{ID: "asset", Kind: "coin", Name: "Example", Symbol: "EX"}, wantErr: true},
		{name: "partial contract identity", asset: Asset{ID: "asset", Kind: "token", Name: "Example", Symbol: "EX", ChainID: "chain"}, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateAsset(tt.asset)
			if (err != nil) != tt.wantErr {
				t.Fatalf("validateAsset() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}
