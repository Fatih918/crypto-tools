# M13.5 performance metrics conventions

This document defines the calculation contract for portfolio performance metrics. The calculator is a pure domain operation over a completed portfolio simulation; it does not change trades, equity observations, or the simulation result.

## M13.5.1 — Trade risk basis

Every completed trade retains `InitialRiskAmount`, calculated as:

`abs(executed entry price - structural stop price) × filled quantity`

The denominator uses the executed entry price and the structural stop fixed when the position was opened. It is independent of the eventual exit price and cannot be reconstructed reliably from the existing trade fields after the fact, so it is persisted on the trade ledger at close time.

The field is a strictly positive canonical decimal string. It is not the portfolio's risk budget, not the maximum-notional cap, and not the realized loss. It is the initial price-risk amount in the portfolio quote currency.

Per-trade realized R is defined as:

`net PnL / InitialRiskAmount`

The numerator is net PnL after trading costs and signed funding/borrow carry. Therefore realized R reflects execution and carry costs while its denominator remains the original structural price-risk amount. This convention is fixed for metric version 1.

## Trade statistics

- Trade classification uses **net PnL**: positive = win, negative = loss, zero = breakeven.
- Win rate = wins / all completed trades × 100.
- Loss rate = losses / all completed trades × 100.
- Breakeven rate = breakeven trades / all completed trades × 100.
- Gross profit/loss are separately summed from positive/negative gross PnL.
- Net profit/loss are separately summed from positive/negative net PnL.
- Profit factor = sum of positive net PnL / absolute sum of negative net PnL. It is undefined when there are no net losses; do not emit infinity or silently substitute zero.
- Net expectancy per trade = sum of net PnL / completed trade count.
- Average win/loss use net PnL and their respective outcome counts.
- Average R / expectancy in R = arithmetic mean of each completed trade's realized R. A missing or invalid risk basis invalidates the metric calculation; it is not silently omitted.

All ratios and monetary aggregates must use exact rational decimal arithmetic internally. Serialization uses canonical decimal strings. Display rounding belongs to presentation, not the domain calculation.

## Equity and return statistics

- Total return = (final equity / initial equity − 1) × 100.
- Period returns use consecutive equity observations and the explicit initial-equity baseline for the first observation.
- Maximum drawdown is the largest peak-to-subsequent-trough decline in the observed equity curve. Report both absolute quote-currency drawdown and percentage drawdown.
- Drawdown uses observed equity snapshots, not intrabar inferred values. It must not claim an intrabar maximum drawdown that the candle/event engine cannot establish.
- Drawdown duration is measured from the timestamp of the preceding equity peak to recovery at or above that peak. An unrecovered drawdown ends at the evaluation end.
- Return calculations require a positive initial equity and a non-empty, strictly chronological equity series with positive equity values. A zero/negative equity point is a failed metric input, not a percentage return.

## Exposure and benchmark

- Time in market is the union duration of completed trade intervals `[entry_at, exit_at)`, clamped to the explicit evaluation window. Overlapping positions are counted once for portfolio time-in-market; this is not gross notional exposure or capital utilization.
- Exposure percentage = union time in market / evaluation-window duration × 100.
- Benchmark comparison is unavailable unless a benchmark equity/return series is explicitly supplied and aligned to the same UTC evaluation window. Never infer a benchmark from an instrument candle series or use a mismatched period.

## Edge cases

- No completed trades: trade ratios, expectancy, profit factor, and average R are unavailable; do not represent them as zero.
- No losses: profit factor is undefined, not infinite.
- No wins: win rate is zero when at least one completed trade exists.
- No drawdown: maximum drawdown is zero.
- No trade intervals: time in market and exposure are zero when the evaluation window is valid.
- Missing benchmark: benchmark metrics have an explicit unavailable status.
- Rejected signals are not trades and do not enter trade denominators.
- `end_of_test` liquidation is a completed trade for trade statistics, but the exit reason remains visible so users can distinguish dataset-boundary closure from strategy exits.

## Versioning and non-goals

The first calculation policy will be `portfolio-performance-v1`. Formula changes require a new policy version. Metrics are descriptive historical statistics, not a prediction, confidence estimate, or investment recommendation. This increment does not add persistence, HTTP endpoints, benchmark ingestion, or strategy optimization.


## M13.5.2 — Calculation engine

The pure-Go `CalculatePerformanceMetrics` operation accepts the immutable simulation result, a positive initial-equity baseline, an explicit UTC evaluation window, the versioned `portfolio-performance-v1` policy, and an optional benchmark equity series.

- Trade metrics are unavailable when there are no completed trades. When trades exist, classification uses net PnL and every trade contributes to realized-R averaging; an invalid risk basis fails the calculation.
- Profit factor has an explicit undefined status when net losses total zero. It is never serialized as infinity or a fabricated numeric value.
- Total return and period returns use exact rational arithmetic. The initial-equity baseline is used for the first period return; subsequent returns use consecutive equity observations.
- Drawdown uses only supplied equity snapshots and the initial-equity baseline. Absolute and percentage maximum drawdown are reported separately; duration is measured peak-to-recovery, or through evaluation end when unrecovered.
- Time in market is calculated as the union of completed trade intervals after clamping them to the evaluation window. Overlapping positions are counted once.
- Benchmark comparison is unavailable when no series is supplied. A supplied series must be strictly chronological, positive, and contain exact observations at both evaluation boundaries; excess return is strategy total return minus benchmark total return in percentage points.
- Equity observations must be positive, chronological, and inside the explicit window. The calculator rejects invalid inputs instead of silently skipping observations or trades.
- Monetary values, ratios, percentages, and realized R are serialized as canonical decimal strings. No binary floating-point arithmetic is used.

The calculator is descriptive only. It does not persist metrics, alter the simulation ledger, add HTTP endpoints, infer benchmark data, or make predictive/investment claims.
