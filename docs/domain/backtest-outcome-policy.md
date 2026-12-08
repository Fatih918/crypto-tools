# Backtest outcome policy

## Status and scope

This document defines the version-1, deterministic outcome-labeling policy for evaluating confirmed pattern detections. It is separate from the M12 pattern-candidate lifecycle and from portfolio-level strategy profitability.

The policy is immutable once attached to an evaluation run. Any change to its parameters or semantics requires a new policy version. The baseline identifier is `pattern-outcome-v1`.

## Approved baseline

| Rule | Version-1 value |
|---|---|
| Stop loss | Structural invalidation level |
| Take profit | 2R |
| Evaluation horizon | 20 candles |
| Same-candle stop/target ambiguity | Conservative: stop loss first |
| Signal availability | After the pattern's final swing is confirmed |
| Entry timing | Open of the next eligible candle |

These are the approved CIP baseline rules, not universal claims about pattern performance. They must be persisted with every outcome evaluation.

## Lifecycle separation

M12 candidate lifecycle (`pending`, `confirmed`, `invalidated`) describes pattern detection and structural confirmation only.

M13 outcome lifecycle is a separate immutable evaluation result:

- `success`: the 2R target is reached before the structural stop.
- `failure`: the structural stop is reached before the 2R target, including conservative same-candle ambiguity.
- `expired`: neither barrier is reached within the complete 20-candle evaluation window.
- `inconclusive`: the evaluation cannot be completed reliably because required market data is missing, invalid, provisional, or otherwise conflicted.

An outcome record must reference the candidate ID and its definition ID/version. Creating an outcome must not mutate the candidate or its transition history. A confirmed candidate is not itself a successful outcome.

## Signal and entry timing

The detection timestamp is the final matched swing's confirmation timestamp. The signal is not actionable before that confirmation is available.

The entry is the open of the next eligible finalized candle after confirmation. The confirmation candle itself must not be used as the entry candle. If no next eligible candle exists in the supplied evaluation data, the result is `inconclusive`.

The evaluator must reject non-chronological, duplicate, non-final, invalid, or unsupported candle input rather than sorting or repairing it. All timestamps are UTC and candle intervals must match the evaluation request.

## Structural stop and 2R target

The structural stop is a strategy/pattern-specific invalidation price supplied by a validated stop resolver or explicit evaluation input. M12's geometric pattern definition does not, by itself, define directional bias or a unique invalidation price. The evaluator must not invent a stop from a ticker, pattern name, or arbitrary swing.

For a long evaluation:

- entry price = next eligible candle open
- stop price must be strictly below entry
- risk per unit = entry price - stop price
- target price = entry price + (2 × risk per unit)

For a short evaluation:

- entry price = next eligible candle open
- stop price must be strictly above entry
- risk per unit = stop price - entry price
- target price = entry price - (2 × risk per unit)

All prices and derived levels must be finite and valid for the instrument's price domain. A missing stop, invalid side, stop on the wrong side of entry, or non-positive risk is a validation error; it must not be silently converted into an outcome. The exact structural-stop resolver and its version must be retained as provenance.

R is the initial per-unit price risk. Outcome labeling is barrier-based; fees, spread, slippage, funding, borrow, position sizing, and portfolio constraints belong to execution simulation and strategy-performance calculations. They must not be silently folded into the pattern outcome label.

## Evaluation window

The entry candle is candle 1. Evaluate exactly 20 consecutive eligible finalized candles, including the entry candle, unless a barrier resolves the outcome earlier.

For each candle, test its OHLC range against the stop and target:

- Long stop touched when low <= stop; long target touched when high >= target.
- Short stop touched when high >= stop; short target touched when low <= target.

If only one barrier is touched, resolve to that barrier. If both are touched within the same OHLC candle and lower-timeframe evidence is not part of this version-1 policy, resolve conservatively as `failure` (stop first). Do not infer intrabar ordering from candle shape or close direction.

If neither barrier is reached after all 20 candles are fully available and valid, resolve to `expired`. If the required 20-candle window cannot be established because data is absent, invalid, provisional, or conflicted before a barrier resolves, resolve to `inconclusive`, not `expired`.

A gap that opens beyond a barrier counts as that barrier being reached at the candle open for outcome classification. Actual simulated fill price and resulting P&L remain the responsibility of the execution/fill engine.

## Determinism and auditability

The evaluator must be a pure deterministic function over:

- immutable candidate identity and definition version
- direction/side
- entry candle and entry price
- structural stop price and stop-resolver identity/version
- ordered finalized candle sequence
- policy ID/version

The result must retain the policy snapshot, entry/stop/target levels, evaluation start/end, number of candles examined, resolution candle/time, outcome reason, and data/provenance references. Identical inputs and versions must produce identical outputs.

The evaluator must not calculate win rate, predictive confidence, profitability, or investment safety. Aggregate pattern outcome statistics must report denominators and counts for success, failure, expired, and inconclusive separately. Strategy profitability metrics are calculated independently by the backtesting engine after execution costs.

## Required test cases

- Long and short structural stop validation and 2R target arithmetic.
- Entry at the next candle open, never the confirmation candle.
- Stop reached before target and target reached before stop.
- Both barriers touched in one OHLC candle resolves to failure.
- Gap through stop/target is detected deterministically.
- No barrier in 20 complete candles resolves to expired.
- Missing/invalid/provisional candle before completion resolves to inconclusive.
- Barrier resolution before a later data gap remains resolved.
- Missing/wrong-side/zero-risk structural stop is rejected.
- Reordered, duplicate, non-final, wrong-timeframe, or invalid candles are rejected.
- Candidate lifecycle and transition history remain unchanged.
- Repeated identical evaluation inputs produce identical output and audit metadata.
