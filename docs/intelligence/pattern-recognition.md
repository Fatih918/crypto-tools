# Pattern recognition

## Scope

The pattern package is a deterministic, pure-Go domain layer. It consumes finalized, quality-checked OHLC candles and produces geometric observations. It does not fetch market data, persist detections, emit buy/sell signals, or claim predictive accuracy.

## Candle input contract

A candle contains an open timestamp, OHLC prices, finality, and quality status. Inputs must be non-empty, contiguous at the caller-supplied positive interval, strictly timestamp-increasing, UTC-offset zero, final, and marked `valid`. OHLC values must be finite and positive, with a consistent high/low range. Gaps are rejected rather than bridged because interpolation could manufacture or suppress a swing point.

Volume is deliberately not part of the swing geometry contract.

## Strict swing-point extraction

`ExtractSwingPoints(candles, interval, leftBars, rightBars)` evaluates each eligible candle against the configured number of preceding and following candles.

- A swing high must have a high strictly greater than every high in both windows.
- A swing low must have a low strictly less than every low in both windows.
- Equal neighboring extrema disqualify the pivot. No tie-breaking or plateau collapsing is inferred.
- Both window sizes must be positive.
- The pivot is emitted only after all `rightBars` candles exist. `ConfirmedAtIndex` and `ConfirmedAt` identify the final candle needed to confirm the pivot, not the pivot candle itself.
- A candle can qualify as both high and low (an outside candle). Such results are ordered high then low for the same pivot index.
- Results are ordered by pivot index, with the high-before-low rule for a shared index.

The rightmost `rightBars` candles are never emitted as confirmed pivots. The algorithm is deterministic for the same ordered candle input and parameters.

## Non-goals for this increment

No named patterns (including Head and Shoulders), candidate/confirmed/invalidated detection lifecycle, geometric scoring, detection statistics, strategy logic, trade signals, persistence, or API integration are included. Those require separate increments and explicit definitions.
