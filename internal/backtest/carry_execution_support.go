package backtest

import (
	"errors"
	"fmt"
	"strings"
)

var ErrUnsupportedCarryMarketConfiguration = errors.New("unsupported carry market configuration")

// ValidateCarryMarketSupport constrains the current production execution path
// to spot-long portfolios. The dataset resolver currently supplies candles
// only; it does not resolve source-backed funding or borrow observations.
// Historical manifests remain readable because this check is applied at
// submission and execution boundaries rather than BacktestReproducibilityInput.Validate.
func ValidateCarryMarketSupport(scopes []InstrumentScope, portfolio PortfolioConfig) error {
	if len(scopes) == 0 {
		return fmt.Errorf("%w: at least one instrument scope is required", ErrUnsupportedCarryMarketConfiguration)
	}
	for _, scope := range scopes {
		if strings.TrimSpace(scope.MarketType) != "spot" {
			return fmt.Errorf("%w: market type %q requires source-backed funding data; only spot is currently supported", ErrUnsupportedCarryMarketConfiguration, scope.MarketType)
		}
	}
	if portfolio.AllowShort {
		return fmt.Errorf("%w: spot short positions require source-backed borrow data; current execution supports spot long-only", ErrUnsupportedCarryMarketConfiguration)
	}
	return nil
}
