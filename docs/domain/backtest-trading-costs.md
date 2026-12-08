# M13.4.1 fill trading-cost model

## Scope

This increment defines a versioned exact-decimal calculator for per-fill fee, spread, and slippage. It does not connect the calculator to portfolio accounting. Funding and borrow costs remain separate carry-cost work.

## Policy and conventions

- Policy identity is explicit: ID and positive version.
- Fee rate is a decimal fraction of executed notional; 0.001 means 0.1%.
- Spread is the full quoted spread in basis points; half is applied adversely to each fill.
- Slippage is an adverse basis-point adjustment applied independently to each fill.
- Buy fills increase reference price; sell fills decrease it.
- Fee uses executed notional. Spread and slippage costs are separately reported against reference notional.
- The default ohlcv-fill-cost-v1 policy is an immutable zero-cost baseline. Non-zero assumptions require a custom policy ID/version.
- Inputs and outputs are decimal strings using exact rational arithmetic.

## Formula

Let P be reference price, Q quantity, S full spread in basis points, L slippage in basis points, and F fee fraction.

- adverse_rate = S / 20000 + L / 10000
- buy executed price = P * (1 + adverse_rate)
- sell executed price = P * (1 - adverse_rate)
- reference notional = P * Q
- executed notional = executed price * Q
- spread cost = reference notional * S / 20000
- slippage cost = reference notional * L / 10000
- fee = executed notional * F
- total cost = spread cost + slippage cost + fee

A sell is rejected if spread plus slippage would produce a non-positive execution price.

## Limitations

- This is an OHLC reference-price approximation, not an order-book or queue-position model.
- The integration layer must apply costs independently to both entry and exit fills.
- No partial fills, market impact, volume participation, maker/taker distinction, rebates, fee tiers, funding schedule, or borrow accrual is modeled.
- This calculator does not change gross P&L, cash, equity, or trade records.
