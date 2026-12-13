# Reference strategy: inverse head-and-shoulders v1

## Status

**Implemented and registered for M14.3; not empirically validated for profitability.**

This is a deterministic research hypothesis, not a profitability claim. The name describes a geometric setup only. It does not imply a reliable reversal or predictive confidence.

## Hypothesis

On finalized Binance Spot-style OHLCV observations, an inverse head-and-shoulders structure followed by a confirmed close above its interpolated neckline may define a testable long-only breakout event. The strategy tests whether that event has positive net expectancy under the existing M13 execution-cost and portfolio model. No expectation of positive performance is assumed.

## Immutable identity and scope

- Strategy ID/version: `cip.pattern.inverse-head-shoulders` / `1`.
- Implementation ID: `inverse-head-shoulders.v1`. It is persisted as `strategy.implementation_id`, included in the immutable run input fingerprint, and checked by the registered executor.
- Market: `spot` only.
- Direction: long only.
- Initial timeframe: `1h` only.
- No short, margin, perpetual, futures, or live-order execution.
- Required inputs: one contiguous series of finalized, quality-valid OHLC candles. Missing, duplicated, provisional, suspect, or non-contiguous observations fail closed; no interpolation or silent gap bridging.

Any behavioral change to geometry, breakout, invalidation, stop, or supported scope requires a new strategy version.

## Pattern geometry

The strategy uses the existing M12 swing extractor and exact-length pattern matcher. A candidate consists of five alternating confirmed swing points:

1. Left shoulder: swing low (L1).
2. First neckline point: swing high (N1).
3. Head: swing low (H).
4. Second neckline point: swing high (N2).
5. Right shoulder: swing low (L2).

The following inclusive constraints define the initial v1 shape:

- Each adjacent swing leg spans 2–20 candles and moves at least 1% in absolute terms.
- L2 is within ±2% of L1, measured relative to L1.
- H is 1–20% below L1 and independently 1–20% below L2.
- The M12 strict-pivot and right-side confirmation rules remain authoritative. A pivot is unavailable until its right-side confirmation window is complete.
- No geometric score, confidence probability, volume filter, or discretionary override is used.

The pattern definition is versioned independently in code and covered by exact fixture tests. Parameter values above are v1 constants, not user-optimized defaults.

## Breakout, invalidation, and timing

After the fifth swing has become observable, inspect only subsequent finalized candles, in chronological order, up to and including 20 candles after the fifth swing's confirmation candle.

For each inspected candle at index i, calculate the neckline by linear interpolation between N1 and N2 using their pivot candle indexes:

`neckline(i) = N1.price + (N2.price - N1.price) * (i - N1.pivotIndex) / (N2.pivotIndex - N1.pivotIndex)`

- Invalidation has precedence: if the candle low is less than or equal to the head price, invalidate the candidate. Do not emit a signal from that candidate, even if the same candle closes above the neckline.
- Otherwise, breakout occurs only when the finalized candle close is strictly greater than the interpolated neckline. A wick above the neckline is insufficient.
- If neither invalidation nor breakout occurs within the 20-candle wait, expire the candidate without a trade.
- The breakout candle's close is the earliest information-availability time. The signal may not be emitted before that candle closes.
- Entry is at the next candle open only. If that exact next candle is absent, invalid, provisional, or outside the evaluation range, no signal is emitted.
- If the next-open entry is at or below the right-shoulder stop, reject the signal; do not widen, move, or substitute the stop.

This timing must be reconciled with M14.2's signal contract: the M12 candidate detection candle must be final, lifecycle resolution must occur at breakout close, and execution must use the first eligible open at or after that resolution timestamp.

## Structural stop and exit

- Stop resolver identity: `inverse-head-shoulders-right-shoulder` / version `1`.
- Long structural stop: the exact low price of L2, the fifth swing point. Stop provenance must identify that exact confirmed swing point.
- Stop must be strictly below the next-open entry. Otherwise reject.
- Exit/target: reuse the existing M13 portfolio engine's fixed 2R target and structural stop, including opening-gap handling and stop-first resolution when stop and target are both touched in one OHLC candle.
- No trailing stop, partial exit, break-even adjustment, discretionary close, or custom time-based exit is introduced in v1.
- The portfolio engine remains responsible for sizing, adverse fills, fees, spread, slippage, cash, position limits, and net P&L. The strategy must not duplicate those calculations.

## Determinism and no-lookahead requirements

- Identical manifest, strategy parameters, and immutable candle snapshot must produce byte-for-byte equivalent ordered signals.
- All candles used for swing extraction and breakout decisions must be final and quality-valid.
- No future candle high/low/close may influence a signal before that candle's close.
- Swing confirmation time, not pivot location time, governs when a point becomes available.
- The breakout candle is decision evidence; the next candle is execution evidence. They must never be conflated.
- Input candles are bounded by the worker's configured dataset limit. The implementation must not create an unbounded secondary copy or load additional history.
- Candidate/signal ordering must be stable by instrument, timeframe, breakout time, then candidate ID.

## Required M14.3 implementation tests

- Exact inverse geometry accepted; wrong swing order, shoulder mismatch, shallow/deep head, and out-of-bound legs rejected.
- No signal before the fifth swing is confirmed or before breakout candle close.
- Neckline interpolation is correct for rising, falling, and flat necklines.
- Close strictly above neckline emits; wick-only touch does not.
- Head-low invalidation takes precedence over a same-candle neckline breakout.
- Breakout outside the 20-candle window expires.
- Right-shoulder stop is exact and evidence-backed; stop at/above entry rejects.
- Missing next-open candle, invalid quality, provisional candle, and data gaps fail closed.
- Repeated execution produces identical ordered signals.
- Context cancellation is honored during bounded candle/candidate processing.
- A real PostgreSQL worker acceptance run executes the exact strategy ID/version through M13 and persists reproducible output before M14.3 is accepted.

## Explicit limitations

This v1 is one deliberately narrow hypothesis on one spot timeframe. It does not establish predictive power, profitability, generalization to other assets/timeframes, or suitability for live trading. M14.4 experiments and M14.5 out-of-sample/walk-forward evaluation are required before drawing performance conclusions.
