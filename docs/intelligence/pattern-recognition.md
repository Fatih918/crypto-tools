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

## Swing sequence normalization

`NormalizeSwingPoints(points)` converts an ordered set of confirmed swing observations into an alternating sequence:

- Consecutive swing highs collapse to the highest price; consecutive swing lows collapse to the lowest price.
- If consecutive same-type points have equal prices, the earlier point is retained. This tie rule is deterministic and avoids inventing a later pivot.
- When a more extreme point replaces the current same-type representative, its own pivot and confirmation metadata are retained. The normalized point therefore never claims confirmation earlier than the selected pivot was actually confirmed.
- Opposite-type points are preserved in their original order. An outside-candle high/low pair at the same pivot index remains high then low.
- Input must be ordered by pivot index and timestamp, use valid high/low types, finite positive prices, and internally consistent confirmation metadata. Invalid sequences are rejected instead of silently sorted or repaired.
- Empty input returns an empty sequence.

Normalization is a geometric preprocessing step, not a pattern detector. It does not impose minimum price movement, time separation, volatility thresholds, or a pattern-specific tolerance.

## Non-goals

No named patterns (including Head and Shoulders), geometric scoring, detection statistics, strategy logic, trade signals, persistence, or API integration are included. Those require separate increments and explicit definitions. The in-memory candidate/confirmed/invalidated lifecycle is defined separately below.

## Swing-leg measurements

`MeasureSwingLegs(points)` derives one measurement for each adjacent pair in a normalized swing sequence:

- The input must satisfy the swing-point ordering and confirmation-metadata contract. Adjacent points must alternate high/low types; callers should pass the output of `NormalizeSwingPoints`.
- Each leg records the source and destination pivot indices/timestamps, direction, start/end prices, signed absolute price change, signed percentage change relative to the start price, bar distance, and elapsed time.
- Low-to-high legs are `up`; high-to-low legs are `down`. Percentage change is `(end - start) / start * 100`.
- All derived numeric movement values must remain finite. Invalid or non-normalized sequences are rejected rather than repaired.
- Empty and single-point inputs return an empty leg slice.
- An outside-candle high/low pair is preserved as a zero-bar, zero-elapsed-time leg. This is a geometric observation, not a tradable-duration movement.

Measurements are descriptive inputs for later geometric definitions. They do not impose significance thresholds, rank patterns, or imply predictive value.

## Versioned geometric pattern definitions

`PatternDefinition` is a declarative, versioned contract for a pattern shape. It contains:

- A stable non-empty definition ID and positive version.
- An ordered sequence of at least two expected swing types. Types must alternate high/low.
- Exactly one `PatternLegConstraint` for each adjacent point pair. Each leg has a minimum bar distance and minimum absolute percentage movement; optional maximum bounds are open when omitted.
- Optional `PatternPriceRelation` constraints between distinct point indexes. The signed percentage difference is calculated as `(targetPrice - referencePrice) / referencePrice * 100` and must fall within the inclusive configured bounds.

Validation rejects unknown swing types, non-alternating point sequences, mismatched leg counts, negative or inverted bounds, non-finite numeric values, out-of-range relation indexes, self-relations, and duplicate directed relation pairs.

The contract deliberately does not assign a pattern matcher, score, confidence, tolerance default, or trading meaning. A future detector must evaluate definitions only against confirmed normalized swing points and measured legs, and must preserve the definition ID/version with each result.


## Deterministic geometric matching

`MatchPatternDefinition(definition, points)` evaluates one exact-length window of normalized confirmed swing points against a validated `PatternDefinition`.

- The swing-type sequence must match exactly and in order.
- Every adjacent measured leg must satisfy its inclusive minimum/optional maximum bar distance and absolute percentage movement.
- Every indexed price relation must satisfy its inclusive signed percentage-difference bounds.
- A structurally valid but non-matching window returns `false`; malformed definitions or invalid swing metadata return an error.
- The matcher does not search across a larger sequence, slide windows, rank candidates, apply tolerances, or infer missing pivots.
- Same-index outside-candle pairs remain eligible when the definition explicitly permits zero-bar and zero-movement minimum bounds. This is a geometric match, not evidence of a tradable move.

The matcher is deterministic and has no scoring, confidence, candidate lifecycle, statistics, persistence, API, or trading-signal behavior.

## Pattern candidate lifecycle

A `PatternCandidate` is created only from a window that successfully matches a validated `PatternDefinition`. The candidate preserves the definition ID/version and a defensive copy of the exact confirmed swing points used for the match.

- Candidate detection time is the final swing point's `ConfirmedAt`, never its earlier pivot time. The complete window must therefore be observable before the candidate exists.
- New candidates start in the `candidate` state. The only permitted terminal states are `confirmed` and `invalidated`.
- A transition requires a UTC timestamp at or after detection and a non-empty reason. Terminal candidates cannot transition again.
- The transition function is pure and does not mutate its input candidate.
- Confirmation/invalidation criteria are intentionally not inferred here. A caller must supply an explicit decision and reason; a future increment must define any price-action rules before automating those decisions.
- The candidate retains the matched swing window as its geometric evidence. It does not claim predictive value, tradeability, or a probability of success.

This increment defines in-memory domain contracts only. It does not add transition history, persistence, API endpoints, sliding-window discovery, scoring, statistics, or trading signals.

## Sliding-window pattern search

`FindPatternMatches(definition, points)` evaluates every contiguous window whose length exactly matches the definition's swing-type sequence.

- The supplied sequence must be ordered, valid, and normalized (alternating high/low points). The function rejects malformed or non-normalized input rather than sorting, repairing, or skipping it.
- Every possible contiguous window is evaluated through the same exact geometric matcher. Windows are visited in ascending input offset; overlapping matches are retained.
- Each result records the definition ID/version, inclusive start/end offsets in the supplied slice, originating candle pivot indexes, and a defensive copy of the matched swing points.
- Empty input or a sequence shorter than the definition returns an empty result. Invalid definitions and malformed sequences return errors.
- One call is bounded to 10,000 swing points. The function returns all matches within that bound; it does not silently truncate results.
- Search results do not assign candidate IDs or lifecycle state. A caller may explicitly create a candidate from a returned match using the candidate lifecycle contract.

This is a deterministic in-memory domain operation. It does not load candles, extract swings, persist results, expose an API, score/rank patterns, calculate confidence, or emit trading signals.


## Search-result candidate generation

`NewPatternCandidates(definition, matches, candidateIDs)` converts validated sliding-window matches into pending in-memory candidates.

- The caller supplies one non-empty candidate ID per match. IDs are mapped positionally and must be unique within the call; identity generation remains outside the domain package.
- The number of IDs must exactly equal the number of matches. Empty matches with empty IDs return an empty result.
- Every match is validated, must carry the supplied definition ID/version, and must be ordered by strictly ascending start offset. Overlapping windows remain valid.
- The geometric match is re-evaluated against the supplied definition before candidate creation. A stale, altered, or mismatched result is rejected rather than trusted.
- Each candidate preserves the matched points, definition identity/version, and final-point confirmation timestamp through the existing candidate lifecycle constructor.
- The operation is deterministic and in-memory. It does not persist candidates, create transition history, infer confirmation/invalidation criteria, expose an API, or emit trading signals.


## Pattern detection lifecycle statistics

`SummarizePatternCandidates(candidates)` validates and aggregates candidate lifecycle observations by pattern definition ID and version.

- Each summary reports total, pending, confirmed, and invalidated candidate counts, plus the earliest and latest candidate detection timestamps.
- Definition versions are separate groups; results are sorted by definition ID and then version for deterministic output.
- Every candidate must pass its lifecycle validation. Duplicate candidate IDs in one aggregation input are rejected.
- Empty input returns an empty result.
- These are descriptive lifecycle counts only. They do not measure pattern accuracy, predictive success, win rate, profitability, or confidence; confirmation and invalidation remain caller-defined decisions.
- The aggregation is pure and in-memory. It does not persist statistics, query historical detections, expose an API, or calculate time-bucketed rates.
