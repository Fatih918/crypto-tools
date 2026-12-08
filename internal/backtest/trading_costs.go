package backtest

import (
	"errors"
	"fmt"
	"math/big"
	"strings"
)

const (
	TradingCostPolicyID      = "ohlcv-fill-cost"
	TradingCostPolicyVersion = 1
)

type TradingCostPolicy struct {
	ID          string `json:"id"`
	Version     int    `json:"version"`
	FeeRate     string `json:"fee_rate"`
	SpreadBPS   int    `json:"spread_bps"`
	SlippageBPS int    `json:"slippage_bps"`
}

func DefaultTradingCostPolicy() TradingCostPolicy {
	return TradingCostPolicy{ID: TradingCostPolicyID, Version: TradingCostPolicyVersion, FeeRate: "0"}
}

func (p TradingCostPolicy) Validate() error {
	if strings.TrimSpace(p.ID) == "" || p.Version <= 0 {
		return errors.New("trading cost policy ID and positive version are required")
	}
	if err := validatePositiveOrZeroDecimal("fee rate", p.FeeRate); err != nil {
		return err
	}
	feeRate, _ := decimalRat(p.FeeRate)
	if feeRate.Cmp(big.NewRat(1, 1)) > 0 {
		return errors.New("fee rate cannot exceed 1")
	}
	if p.SpreadBPS < 0 || p.SpreadBPS > 10000 {
		return errors.New("spread basis points must be between 0 and 10000")
	}
	if p.SlippageBPS < 0 || p.SlippageBPS > 10000 {
		return errors.New("slippage basis points must be between 0 and 10000")
	}
	if p.ID == TradingCostPolicyID && p.Version == TradingCostPolicyVersion &&
		(p.FeeRate != "0" || p.SpreadBPS != 0 || p.SlippageBPS != 0) {
		return errors.New("ohlcv-fill-cost-v1 parameters are immutable")
	}
	return nil
}

type FillCostInput struct {
	ReferencePrice string             `json:"reference_price"`
	Quantity       string             `json:"quantity"`
	Side           ExecutionOrderSide `json:"side"`
}

type FillCostBreakdown struct {
	ReferencePrice    string `json:"reference_price"`
	ExecutedPrice     string `json:"executed_price"`
	Quantity          string `json:"quantity"`
	ReferenceNotional string `json:"reference_notional"`
	ExecutedNotional  string `json:"executed_notional"`
	Fee               string `json:"fee"`
	SpreadCost        string `json:"spread_cost"`
	SlippageCost      string `json:"slippage_cost"`
	TotalCost         string `json:"total_cost"`
}

func CalculateFillCosts(policy TradingCostPolicy, input FillCostInput) (FillCostBreakdown, error) {
	if err := policy.Validate(); err != nil {
		return FillCostBreakdown{}, fmt.Errorf("trading cost policy: %w", err)
	}
	if input.Side != OrderSideBuy && input.Side != OrderSideSell {
		return FillCostBreakdown{}, errors.New("fill cost side must be buy or sell")
	}
	if err := validatePositiveDecimal("reference price", input.ReferencePrice); err != nil {
		return FillCostBreakdown{}, err
	}
	if err := validatePositiveDecimal("fill quantity", input.Quantity); err != nil {
		return FillCostBreakdown{}, err
	}

	reference, _ := decimalRat(input.ReferencePrice)
	quantity, _ := decimalRat(input.Quantity)
	spreadRate := big.NewRat(int64(policy.SpreadBPS), 20000)
	slippageRate := big.NewRat(int64(policy.SlippageBPS), 10000)
	adverseRate := new(big.Rat).Add(spreadRate, slippageRate)
	if input.Side == OrderSideSell && adverseRate.Cmp(big.NewRat(1, 1)) >= 0 {
		return FillCostBreakdown{}, errors.New("sell spread and slippage must leave a positive executed price")
	}
	priceFactor := new(big.Rat).SetInt64(1)
	if input.Side == OrderSideBuy {
		priceFactor.Add(priceFactor, adverseRate)
	} else {
		priceFactor.Sub(priceFactor, adverseRate)
	}
	executed := new(big.Rat).Mul(reference, priceFactor)
	referenceNotional := new(big.Rat).Mul(reference, quantity)
	executedNotional := new(big.Rat).Mul(executed, quantity)
	spreadCost := new(big.Rat).Mul(referenceNotional, spreadRate)
	slippageCost := new(big.Rat).Mul(referenceNotional, slippageRate)
	feeRate, _ := decimalRat(policy.FeeRate)
	fee := new(big.Rat).Mul(executedNotional, feeRate)
	total := new(big.Rat).Add(spreadCost, slippageCost)
	total.Add(total, fee)
	return FillCostBreakdown{
		ReferencePrice: canonicalDecimalRat(reference), ExecutedPrice: canonicalDecimalRat(executed),
		Quantity: canonicalDecimalRat(quantity), ReferenceNotional: canonicalDecimalRat(referenceNotional),
		ExecutedNotional: canonicalDecimalRat(executedNotional), Fee: canonicalDecimalRat(fee),
		SpreadCost: canonicalDecimalRat(spreadCost), SlippageCost: canonicalDecimalRat(slippageCost),
		TotalCost: canonicalDecimalRat(total),
	}, nil
}
