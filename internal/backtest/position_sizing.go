package backtest

import (
	"errors"
	"fmt"
	"math/big"
	"strings"
)

var ErrPositionSizeBelowMinimum = errors.New("calculated position quantity is below minimum quantity")

// PositionSizingInput contains the exact decimal inputs needed for fixed-risk
// sizing. Equity is the portfolio equity at the decision timestamp.
type PositionSizingInput struct {
	Equity     string             `json:"equity"`
	EntryPrice string             `json:"entry_price"`
	StopPrice  string             `json:"stop_price"`
	Side       PatternOutcomeSide `json:"side"`
}

// PositionSizingResult records the exact sizing calculation. RiskAmount is
// the planned loss at the structural stop before trading costs; Notional is
// quantity multiplied by entry price.
type PositionSizingResult struct {
	Quantity          string `json:"quantity"`
	RiskBudget        string `json:"risk_budget"`
	RiskAmount        string `json:"risk_amount"`
	Notional          string `json:"notional"`
	WasNotionalCapped bool   `json:"was_notional_capped"`
}

// CalculateFixedRiskPositionSize applies the fixed-risk budget, maximum
// notional cap, and quantity-step floor using exact rational arithmetic.
// It never rounds quantity up. This pure function sizes against the supplied
// entry price; the portfolio engine supplies the cost-adjusted executed price.
// Fees are accounted for separately and carry costs remain outside M13.4. 
func CalculateFixedRiskPositionSize(policy PositionSizingPolicy, input PositionSizingInput) (PositionSizingResult, error) {
	if err := policy.Validate(); err != nil {
		return PositionSizingResult{}, fmt.Errorf("position sizing policy: %w", err)
	}
	if policy.Method != "fixed_risk" {
		return PositionSizingResult{}, errors.New("unsupported position sizing method")
	}
	if input.Side != OutcomeSideLong && input.Side != OutcomeSideShort {
		return PositionSizingResult{}, errors.New("position sizing side must be long or short")
	}
	for _, item := range []struct {
		name  string
		value string
	}{
		{name: "equity", value: input.Equity},
		{name: "entry price", value: input.EntryPrice},
		{name: "stop price", value: input.StopPrice},
	} {
		if err := validatePositiveDecimal(item.name, item.value); err != nil {
			return PositionSizingResult{}, err
		}
	}

	equity, _ := decimalRat(input.Equity)
	entry, _ := decimalRat(input.EntryPrice)
	stop, _ := decimalRat(input.StopPrice)
	step, _ := decimalRat(policy.QuantityStep)
	minimum, _ := decimalRat(policy.MinimumQuantity)

	if input.Side == OutcomeSideLong && stop.Cmp(entry) >= 0 {
		return PositionSizingResult{}, errors.New("long sizing requires stop price below entry price")
	}
	if input.Side == OutcomeSideShort && stop.Cmp(entry) <= 0 {
		return PositionSizingResult{}, errors.New("short sizing requires stop price above entry price")
	}

	riskPerUnit := new(big.Rat).Sub(entry, stop)
	if riskPerUnit.Sign() < 0 {
		riskPerUnit.Neg(riskPerUnit)
	}
	riskBudget := new(big.Rat).Mul(equity, new(big.Rat).SetFrac(big.NewInt(int64(policy.RiskBudgetBPS)), big.NewInt(10000)))
	maxNotional := new(big.Rat).Mul(equity, new(big.Rat).SetFrac(big.NewInt(int64(policy.MaxNotionalBPS)), big.NewInt(10000)))

	riskQuantity := new(big.Rat).Quo(riskBudget, riskPerUnit)
	notionalQuantity := new(big.Rat).Quo(maxNotional, entry)
	wasCapped := notionalQuantity.Cmp(riskQuantity) < 0
	quantityBeforeStep := new(big.Rat).Set(riskQuantity)
	if wasCapped {
		quantityBeforeStep.Set(notionalQuantity)
	}

	// Floor to an integer number of quantity steps. big.Int.Quo truncates
	// toward zero; all values here are positive, so this is a floor.
	stepCount := new(big.Int).Quo(
		new(big.Int).Mul(quantityBeforeStep.Num(), step.Denom()),
		new(big.Int).Mul(quantityBeforeStep.Denom(), step.Num()),
	)
	quantity := new(big.Rat).Mul(new(big.Rat).SetInt(stepCount), step)
	if quantity.Sign() <= 0 || quantity.Cmp(minimum) < 0 {
		return PositionSizingResult{}, ErrPositionSizeBelowMinimum
	}

	riskAmount := new(big.Rat).Mul(quantity, riskPerUnit)
	notional := new(big.Rat).Mul(quantity, entry)
	return PositionSizingResult{
		Quantity:          canonicalDecimalRat(quantity),
		RiskBudget:        canonicalDecimalRat(riskBudget),
		RiskAmount:        canonicalDecimalRat(riskAmount),
		Notional:          canonicalDecimalRat(notional),
		WasNotionalCapped: wasCapped,
	}, nil
}

// canonicalDecimalRat converts a finite base-10 rational to a non-exponent
// decimal string without rounding.
func canonicalDecimalRat(value *big.Rat) string {
	denominator := new(big.Int).Set(value.Denom())
	two, five := big.NewInt(2), big.NewInt(5)
	twoCount, fiveCount := 0, 0
	remainder := new(big.Int)
	for {
		quotient := new(big.Int)
		quotient.QuoRem(denominator, two, remainder)
		if remainder.Sign() != 0 {
			break
		}
		denominator = quotient
		twoCount++
	}
	for {
		quotient := new(big.Int)
		quotient.QuoRem(denominator, five, remainder)
		if remainder.Sign() != 0 {
			break
		}
		denominator = quotient
		fiveCount++
	}
	if denominator.Cmp(big.NewInt(1)) != 0 {
		// This should be unreachable for products of finite decimal inputs.
		return value.FloatString(18)
	}
	scale := twoCount
	if fiveCount > scale {
		scale = fiveCount
	}
	scaled := new(big.Int).Mul(value.Num(), new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(scale)), nil))
	scaled.Quo(scaled, value.Denom())
	negative := scaled.Sign() < 0
	digits := new(big.Int).Abs(scaled).String()
	if scale > 0 {
		for len(digits) <= scale {
			digits = "0" + digits
		}
		digits = digits[:len(digits)-scale] + "." + digits[len(digits)-scale:]
		digits = strings.TrimRight(digits, "0")
		digits = strings.TrimRight(digits, ".")
	}
	if digits == "" {
		digits = "0"
	}
	if negative && digits != "0" {
		return "-" + digits
	}
	return digits
}
