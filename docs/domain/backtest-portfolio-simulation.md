# M13.3.2.2.1 portfolio simulation contracts

## Purpose

Define the validated input/output boundary for a deterministic event-driven portfolio simulator. This increment introduces contracts only; it does not execute orders or mutate portfolio state.

## Request

A simulation request binds:
- a run ID and SHA-256 dataset fingerprint;
- a UTC evaluation range;
- one or more instrument/timeframe scopes;
- the validated portfolio configuration and immutable execution policy;
- confirmed signals with candidate identity, side, structural stop, and information-availability timestamp;
- finalized, valid OHLC candles represented as canonical decimal strings.

Every signal must resolve to an exact candle open timestamp in its declared instrument/timeframe series. The simulator must not silently advance a signal to a later candle. Candidate IDs are unique within a request. Candle series are strictly chronological and OHLC geometry is validated before simulation.

## Deterministic ordering

Signals sharing a confirmation timestamp are ordered by candidate ID. The helper returns a sorted copy and never mutates caller input. The event engine must define and test the ordering between same-timestamp exits and new entries before changing portfolio state.

## Output

The result contract carries:
- completed `TradeRecord` values, including instrument, timeframe, quantity, entry/exit prices, full UTC entry/exit timestamps, exit reason, and gross P&L;
- timestamped portfolio cash/equity snapshots and open-position count;
- explicit rejected-order records with candidate ID, timestamp, and reason.

All accounting values remain canonical decimal strings. UTC timestamps preserve the full instant; presentation layers may render them in a selected local timezone without changing stored values.

## Baseline accounting semantics for the event engine

- No leverage or borrowing is implied by `AllowShort`.
- Long entries require cash for full entry notional.
- Short entries, when explicitly enabled, reserve full entry notional as collateral; this is a 1x cash-collateral model, not margin/leverage.
- An order is all-or-none. If cash, quantity minimum, or position-count constraints fail, reject it with a reason; do not silently reduce quantity.
- The M13.4 cost model is not applied in this increment. Gross P&L must not be labelled net P&L.
- Missing/invalid candle intervals must never be bridged by looking ahead. The event engine must produce an explicit deterministic rejection/termination outcome for affected orders or open positions.

## Scope boundary

This increment does not implement the event loop, order/fill creation, barrier execution, cash reservation, mark-to-market, or ledger generation. Those are M13.3.2.2.2. Trading costs remain M13.4.
