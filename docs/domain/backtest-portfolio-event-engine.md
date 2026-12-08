# M13.3.2.2.2 deterministic portfolio event engine

## Execution model

The pure-Go `SimulatePortfolio` function validates the complete request before processing it. Candle events are ordered by UTC open time and then instrument/timeframe key. Signals sharing an execution timestamp are processed by candidate ID. Input slices are not mutated.

At each candle timestamp the engine:
1. Resolves opening gaps for positions already open. A stop gap or target gap fills at the candle open.
2. Processes confirmed signals at that exact candle open. No signal is shifted to a later candle.
3. Applies all-or-none fixed-risk sizing and cash, short-permission, and open-position constraints. Rejected signals produce an explicit reason; quantities are never silently reduced.
4. Evaluates intrabar barriers for positions, including positions opened at that candle's open. If stop and target are both touched, the stop wins.
5. Updates close marks and appends an exact-decimal equity snapshot.

## Accounting

- Every simulation request includes a validated, versioned trading-cost policy; the exact policy is copied into the result.
- Entry sizing uses the adverse executed entry price. Long entries are buys; short entries are sells. Structural stop geometry and the 2R target are measured from the executed entry price.
- Long entries debit executed notional plus entry fee from available cash. Long exits credit executed proceeds less exit fee.
- Enabled shorts reserve executed entry notional as cash collateral and debit entry fee separately. Short exits release collateral plus executed-price P&L less exit fee.
- Equity marks open longs at latest close and shorts using executed entry basis plus unrealized P&L. Entry costs therefore affect equity immediately.
- Trade `GrossPnL` uses reference OHLC prices; `NetPnL` deducts both fill fees, spread, and slippage. Executed prices and per-side cost breakdowns are retained. Cash movement reconciles to net P&L for a completed trade.
- Short positions are not leveraged and do not borrow assets or quote currency.
- Fixed-risk sizing uses portfolio equity at the decision timestamp, the cost-adjusted executed entry price, structural stop, risk budget, maximum notional, and quantity-step flooring.
- Gross and net P&L are exact decimal arithmetic. Funding and borrow carry remain outside this increment and require explicit schedule/rate inputs.

## Barrier and data-quality rules

- Opening gaps are evaluated before intrabar high/low.
- Long and short stop/target barriers use the structural stop and a 2R target.
- Same-candle stop/target ambiguity resolves stop-first.
- A missing interval while a position is open fails the simulation with an explicit data-gap error. The engine does not bridge the gap or fabricate an exit price.
- Positions still open at the end of supplied data are closed at that series' final close and labelled `end_of_test`; this is a dataset-boundary liquidation, not a stop/target outcome.
- A signal is rejected if shorting is disabled, another position already exists for that instrument/timeframe, the position limit is reached, sizing fails, or available cash cannot fund the full notional.

## Output and limitations

The result contains completed trade records with reference and executed prices, per-fill cost breakdowns, gross/net P&L, UTC timestamps, exit reason, chronological equity snapshots, explicit order rejections, and the cost policy used. The engine is an in-memory deterministic domain component. It does not persist runs, create public APIs, execute live orders, accrue funding/borrow carry, or calculate performance metrics.
