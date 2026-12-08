# M13.2 deterministic event timeline and outcome evaluation

## Information availability

- A pattern signal is actionable only at its UTC confirmation timestamp, defined as the close/availability time of the final confirmation candle.
- Entry occurs at the open of the candle whose OpenTime exactly equals SignalConfirmedAt. The entry candle is included as candle 1 of the 20-candle horizon.
- A later first candle is not silently substituted for the missing entry candle; the outcome is inconclusive.
- OHLC high, low, and close are treated as known only after that candle closes. Evaluation walks finalized candles in chronological order and never reads a future candle to resolve an earlier event.

## Outcome barriers

- Structural stop is supplied with a versioned resolver reference. It must be on the loss side of entry (below entry for long, above entry for short).
- Risk is the absolute entry-to-stop distance. Target is entry plus/minus 2R according to side.
- For each candle, opening gaps are considered before intrabar range. A stop or target crossed by the opening price is treated as reached at that open; otherwise high/low determine barrier touches.
- If both stop and target are touched in one OHLC candle, stop wins. This is the approved conservative ambiguity rule.
- First barrier reached ends evaluation. Stop maps to failure; target maps to success.

## Horizon and data quality

- Evaluate at most 20 finalized candles, including entry candle.
- If neither barrier is reached after 20 valid contiguous candles, status is expired.
- Missing entry candle, insufficient history, non-final/invalid OHLC, or a gap before resolution produces inconclusive, not expired.
- A resolved outcome records the candle close as ResolvedAt. Expiry records the close of candle 20.
- Pattern candidate lifecycle is never mutated by outcome evaluation.

## Scope

This increment implements a deterministic pure-Go pattern outcome evaluator and its event timing contract. It does not simulate portfolio orders, partial fills, cash/position constraints, apply fees/spread/slippage to P&L, persist runs, or expose HTTP/worker APIs. Those belong to later M13 increments.
