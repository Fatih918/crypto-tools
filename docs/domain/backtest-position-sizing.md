# M13.3.2.1 fixed-risk position sizing

## Purpose

Implement the deterministic fixed-risk sizing primitive used by the portfolio simulator. The function is pure, transport-independent, and uses exact rational arithmetic over canonical decimal strings.

## Calculation

Given portfolio equity, entry price, structural stop, and the versioned sizing policy:

1. Risk budget = equity × risk budget basis points / 10,000.
2. Risk per unit = absolute difference between entry and structural stop.
3. Risk-based quantity = risk budget / risk per unit.
4. Maximum-notional quantity = (equity × maximum-notional basis points / 10,000) / entry price.
5. Select the smaller quantity, then floor it to an integer multiple of the configured quantity step.
6. Reject the result when it is zero or below the configured minimum quantity.

The result reports quantity, risk budget, planned stop risk, notional, and whether the notional cap constrained the risk-based quantity.

## Determinism and precision

- All inputs and outputs are canonical base-10 decimal strings.
- Arithmetic uses `math/big.Rat`; no binary floating-point conversion or intermediate rounding is used.
- Quantity is never rounded up.
- Long positions require stop below entry; short positions require stop above entry.
- Invalid inputs and below-minimum quantities are explicit errors.
- The calculation excludes fees, spread, and slippage. M13.4 will apply the versioned trading-cost model.

## Scope boundary

This increment does not reserve cash, enforce portfolio-wide open-position limits, create orders/fills, mutate portfolio state, or produce trade/equity ledgers. Those belong to M13.3.2.2, the event-driven portfolio simulator.
