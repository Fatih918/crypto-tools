package backtest

import (
	"errors"
	"testing"
)

func validSizingPolicy() PositionSizingPolicy {
	return PositionSizingPolicy{
		Method: "fixed_risk", RiskBudgetBPS: 100, MaxNotionalBPS: 5000,
		QuantityStep: "0.001", MinimumQuantity: "0.001",
	}
}

func TestCalculateFixedRiskPositionSize(t *testing.T) {
	result, err := CalculateFixedRiskPositionSize(validSizingPolicy(), PositionSizingInput{
		Equity: "10000", EntryPrice: "100", StopPrice: "95", Side: OutcomeSideLong,
	})
	if err != nil {
		t.Fatalf("calculate position size: %v", err)
	}
	if result.Quantity != "20" || result.RiskBudget != "100" ||
		result.RiskAmount != "100" || result.Notional != "2000" || result.WasNotionalCapped {
		t.Fatalf("unexpected sizing result: %+v", result)
	}
}

func TestCalculateFixedRiskPositionSizeAppliesNotionalCap(t *testing.T) {
	result, err := CalculateFixedRiskPositionSize(validSizingPolicy(), PositionSizingInput{
		Equity: "10000", EntryPrice: "100", StopPrice: "99", Side: OutcomeSideLong,
	})
	if err != nil {
		t.Fatalf("calculate capped position size: %v", err)
	}
	if result.Quantity != "50" || result.Notional != "5000" ||
		result.RiskAmount != "50" || !result.WasNotionalCapped {
		t.Fatalf("unexpected capped sizing result: %+v", result)
	}
}

func TestCalculateFixedRiskPositionSizeRoundsDownToQuantityStep(t *testing.T) {
	policy := validSizingPolicy()
	policy.QuantityStep = "0.3"
	policy.MinimumQuantity = "0.3"
	result, err := CalculateFixedRiskPositionSize(policy, PositionSizingInput{
		Equity: "1000", EntryPrice: "100", StopPrice: "90", Side: OutcomeSideLong,
	})
	if err != nil {
		t.Fatalf("calculate stepped position size: %v", err)
	}
	if result.Quantity != "0.9" || result.RiskAmount != "9" || result.Notional != "90" {
		t.Fatalf("quantity was not floored to step: %+v", result)
	}
}

func TestCalculateFixedRiskPositionSizeSupportsShortGeometry(t *testing.T) {
	result, err := CalculateFixedRiskPositionSize(validSizingPolicy(), PositionSizingInput{
		Equity: "10000", EntryPrice: "100", StopPrice: "105", Side: OutcomeSideShort,
	})
	if err != nil {
		t.Fatalf("calculate short position size: %v", err)
	}
	if result.Quantity != "20" || result.RiskAmount != "100" {
		t.Fatalf("unexpected short sizing result: %+v", result)
	}
}

func TestCalculateFixedRiskPositionSizeRejectsBelowMinimum(t *testing.T) {
	policy := validSizingPolicy()
	policy.QuantityStep = "1"
	policy.MinimumQuantity = "1"
	_, err := CalculateFixedRiskPositionSize(policy, PositionSizingInput{
		Equity: "100", EntryPrice: "100", StopPrice: "99", Side: OutcomeSideLong,
	})
	if !errors.Is(err, ErrPositionSizeBelowMinimum) {
		t.Fatalf("expected below-minimum error, got %v", err)
	}
}

func TestCalculateFixedRiskPositionSizeRejectsInvalidInputs(t *testing.T) {
	tests := []struct {
		name  string
		input PositionSizingInput
	}{
		{name: "zero equity", input: PositionSizingInput{Equity: "0", EntryPrice: "100", StopPrice: "95", Side: OutcomeSideLong}},
		{name: "invalid long stop", input: PositionSizingInput{Equity: "1000", EntryPrice: "100", StopPrice: "100", Side: OutcomeSideLong}},
		{name: "invalid short stop", input: PositionSizingInput{Equity: "1000", EntryPrice: "100", StopPrice: "95", Side: OutcomeSideShort}},
		{name: "invalid side", input: PositionSizingInput{Equity: "1000", EntryPrice: "100", StopPrice: "95", Side: "sideways"}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if _, err := CalculateFixedRiskPositionSize(validSizingPolicy(), test.input); err == nil {
				t.Fatal("expected invalid sizing input to be rejected")
			}
		})
	}
}

func TestCanonicalDecimalRatPreservesExactFiniteDecimals(t *testing.T) {
	value, ok := decimalRat("12.3400")
	if !ok {
		t.Fatal("parse decimal")
	}
	if got := canonicalDecimalRat(value); got != "12.34" {
		t.Fatalf("canonical decimal = %q, want 12.34", got)
	}
}
