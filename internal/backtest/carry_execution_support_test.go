package backtest

import (
	"errors"
	"testing"
)

func TestValidateCarryMarketSupportAllowsSpotLongOnly(t *testing.T) {
	err := ValidateCarryMarketSupport([]InstrumentScope{
		{InstrumentID: "BTCUSDT", VenueID: "binance_spot", MarketType: "spot", Timeframe: "1h"},
	}, PortfolioConfig{AllowShort: false})
	if err != nil {
		t.Fatalf("spot long-only rejected: %v", err)
	}
}

func TestValidateCarryMarketSupportRejectsSpotShortWithoutBorrowSource(t *testing.T) {
	err := ValidateCarryMarketSupport([]InstrumentScope{
		{InstrumentID: "BTCUSDT", VenueID: "binance_spot", MarketType: "spot", Timeframe: "1h"},
	}, PortfolioConfig{AllowShort: true})
	if !errors.Is(err, ErrUnsupportedCarryMarketConfiguration) {
		t.Fatalf("error = %v, want ErrUnsupportedCarryMarketConfiguration", err)
	}
}

func TestValidateCarryMarketSupportRejectsNonSpotWithoutFundingSource(t *testing.T) {
	err := ValidateCarryMarketSupport([]InstrumentScope{
		{InstrumentID: "BTCUSDT-PERP", VenueID: "binance", MarketType: "perpetual", Timeframe: "1h"},
	}, PortfolioConfig{AllowShort: false})
	if !errors.Is(err, ErrUnsupportedCarryMarketConfiguration) {
		t.Fatalf("error = %v, want ErrUnsupportedCarryMarketConfiguration", err)
	}
}

func TestValidateCarryMarketSupportRejectsEmptyScopes(t *testing.T) {
	if err := ValidateCarryMarketSupport(nil, PortfolioConfig{}); !errors.Is(err, ErrUnsupportedCarryMarketConfiguration) {
		t.Fatalf("error = %v, want ErrUnsupportedCarryMarketConfiguration", err)
	}
}
