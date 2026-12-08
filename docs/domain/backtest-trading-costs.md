# M13.4 trading-cost model and portfolio integration

## Scope

M13.4.1 defines a versioned exact-decimal calculator for per-fill fee, spread, and slippage. M13.4.2 applies that calculator to both sides of every portfolio trade and reconciles cash, equity, gross P&L, and net P&L. Funding and borrow costs remain separate M13.4.3 carry-cost work.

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

## Portfolio integration (M13.4.2)

- Every `PortfolioSimulationRequest` must carry a valid `TradingCostPolicy`; an omitted/zero-value policy is rejected. The result preserves the exact policy used.
- Position sizing uses the adverse executed entry price, not the unadjusted candle open. Structural stop geometry is checked against that executed price, and the 2R target is measured from it.
- Entry and exit are costed independently. Long entries are buys and exits are sells; short entries are sells and exits are buys.
- `TradeRecord.EntryPrice` and `ExitPrice` retain OHLC reference prices. `ExecutedEntryPrice` and `ExecutedExitPrice` record adverse prices actually used for accounting.
- `GrossPnL` is reference-price P&L. `NetPnL` equals gross P&L minus entry/exit fees, spread, and slippage. The trade stores each side's breakdown and a reconciled total.
- Portfolio cash uses executed notionals and fees. Open-position equity marks use the executed entry basis; short collateral is based on executed entry notional. The completed trade's cash movement reconciles to net P&L.
- The default policy remains explicitly zero-cost. It preserves the prior baseline while ensuring the assumptions are still present in the run request and result.

## Limitations

- This is an OHLC reference-price approximation, not an order-book or queue-position model.
- The integration layer must apply costs independently to both entry and exit fills.
- No partial fills, market impact, volume participation, maker/taker distinction, rebates, fee tiers, funding schedule, or borrow accrual is modeled.
- This remains an OHLC reference-price approximation, not an order-book or queue-position model.
