# M13.3.2.2.2 deterministic portfolio event engine

## Execution model

The pure-Go `SimulatePortfolio` function validates the complete request before processing it. Candle events are ordered by UTC open time and then instrument/timeframe key. Signals sharing an execution timestamp are processed by candidate ID. Input slices are not mutated.

At each candle timestamp the engine:
1. Resolves opening gaps for positions already open. A stop gap or target gap fills at the candle open.
2. Processes confirmed signals at that exact candle open. No signal is shifted to a later candle.
3. Applies all-or-none fixed-risk sizing and cash, short-permission, and open-position constraints. Rejected signals produce an explicit reason; quantities are never silently reduced.
4. Evaluates intrabar barriers for positions, including positions opened at that candle's open. If stop and target are both touched, the stop wins.
5. Applies explicitly supplied funding settlements and borrow accruals after opening-gap exits but before new entries; same-time events are ordered by event ID.
6. Evaluates intrabar barriers and updates close marks, then appends an exact-decimal equity snapshot.

## Accounting

- Every simulation request includes a validated, versioned trading-cost policy; the exact policy is copied into the result.
- Entry sizing uses the adverse executed entry price. Long entries are buys; short entries are sells. Structural stop geometry and the 2R target are measured from the executed entry price.
- Long entries debit executed notional plus entry fee from available cash. Long exits credit executed proceeds less exit fee.
- Enabled shorts reserve executed entry notional as cash collateral and debit entry fee separately. Short exits release collateral plus executed-price P&L less exit fee.
- Equity marks open longs at latest close and shorts using executed entry basis plus unrealized P&L. Entry costs therefore affect equity immediately.
- Trade `GrossPnL` uses reference OHLC prices; `NetPnL` deducts fill fees, spread, slippage, and signed carry cost. `TotalTradingCost` and `TotalCarryCost` are reported separately. Funding credits are represented as negative carry cost; borrow accrual is non-negative.
- Every closed trade stores `InitialRiskAmount = abs(executed entry price - structural stop price) × quantity` as a positive exact decimal. This preserves the initial structural price-risk denominator required for realized R metrics; it is not the configured risk budget or realized loss.
- Funding events settle at their explicit timestamp only when a matching position is open. Borrow intervals are booked at their explicit end timestamp and must be fully contained in the matching short position lifetime. Instrument/timeframe, side, and exact quantity must match the open position.
- Carry debit reduces available cash; a funding credit increases it. The simulator rejects a carry debit that would make available cash negative. Every applied event creates a source-attributed carry record linked to the resulting trade, and result validation reconciles record totals with each trade.
- At a shared candle timestamp, opening-gap exits happen first, then funding events, then borrow intervals, then new entries. Thus a position closed by an opening gap is not charged at that timestamp, and a new position cannot receive an earlier settlement. Intrabar exits occur after settlement.
- Cash movement reconciles to trade net P&L for a completed trade, including carry.
- Short positions are not leveraged and do not borrow assets or quote currency.
- Fixed-risk sizing uses portfolio equity at the decision timestamp, the cost-adjusted executed entry price, structural stop, risk budget, maximum notional, and quantity-step flooring.
- Gross and net P&L are exact decimal arithmetic. Funding and borrow carry are applied only from explicit source-backed event/interval inputs; no settlement schedule or rate is inferred from OHLC candles.

## Barrier and data-quality rules

- Opening gaps are evaluated before intrabar high/low.
- Long and short stop/target barriers use the structural stop and a 2R target.
- Same-candle stop/target ambiguity resolves stop-first.
- A missing interval while a position is open fails the simulation with an explicit data-gap error. The engine does not bridge the gap or fabricate an exit price.
- Positions still open at the end of supplied data are closed at that series' final close and labelled `end_of_test`; this is a dataset-boundary liquidation, not a stop/target outcome.
- A signal is rejected if shorting is disabled, another position already exists for that instrument/timeframe, the position limit is reached, sizing fails, or available cash cannot fund the full notional.

## Output and limitations

The result contains completed trade records with reference and executed prices, per-fill cost breakdowns, gross/net P&L, initial structural risk amount, UTC timestamps, exit reason, chronological equity snapshots, explicit order rejections, and the cost policy used. The engine is an in-memory deterministic domain component. It does not persist runs, create public APIs, execute live orders, accrue funding/borrow carry, or calculate performance metrics.
