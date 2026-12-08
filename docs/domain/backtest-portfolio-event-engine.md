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

- Long entries reserve full entry notional from available cash. Equity marks the open long at the latest close.
- Enabled shorts reserve full entry notional as cash collateral. Equity includes available cash, reserved collateral, and short unrealized P&L. On close, collateral plus realized gross P&L returns to available cash.
- Short positions are not leveraged and do not borrow assets or quote currency.
- Fixed-risk sizing uses portfolio equity at the decision timestamp, risk budget, maximum notional, and quantity-step flooring.
- Gross P&L is exact decimal arithmetic. Fees, spread, slippage, funding, and borrow costs are intentionally excluded until M13.4.

## Barrier and data-quality rules

- Opening gaps are evaluated before intrabar high/low.
- Long and short stop/target barriers use the structural stop and a 2R target.
- Same-candle stop/target ambiguity resolves stop-first.
- A missing interval while a position is open fails the simulation with an explicit data-gap error. The engine does not bridge the gap or fabricate an exit price.
- Positions still open at the end of supplied data are closed at that series' final close and labelled `end_of_test`; this is a dataset-boundary liquidation, not a stop/target outcome.
- A signal is rejected if shorting is disabled, another position already exists for that instrument/timeframe, the position limit is reached, sizing fails, or available cash cannot fund the full notional.

## Output and limitations

The result contains completed trade records with instrument, timeframe, entry/exit price and UTC timestamps, exit reason, and gross P&L; chronological equity snapshots; and explicit order rejections. The engine is an in-memory deterministic domain component. It does not persist runs, create public APIs, execute live orders, apply trading costs, or calculate performance metrics.
