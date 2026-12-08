# Backtest domain contracts

## Scope

M13.1 defines transport- and storage-independent contracts for a reproducible backtest request and a pattern-outcome evaluation request. It does not implement candle loading, event ordering, fills, costs, persistence, APIs, or outcome evaluation.

## Backtest run request

A valid run request binds:
- immutable strategy identity (ID and positive version) and a JSON-object parameter document;
- dataset identity, provider ID, and a SHA-256 fingerprint of canonical dataset bytes;
- instrument, venue, market type, and positive integer timeframe (m, h, d, or w);
- UTC evaluation start/end range, with start strictly before end;
- explicit execution model and finite, non-negative fee, spread, slippage, funding, and borrow assumptions;
- explicit universe-selection policy, including point-in-time policy when historical universe membership is available.

The caller is responsible for supplying canonical parameter JSON and canonical dataset bytes. The fingerprint helper hashes the exact bytes provided; it does not normalize datasets.

## Pattern outcome contracts

The default immutable policy is pattern-outcome-v1:
- structural stop;
- target at 2R;
- 20 finalized candles, counting the entry candle;
- entry at the next eligible candle open after final swing confirmation;
- same-candle stop/target ambiguity resolves stop-first (failure).

The evaluation request references the candidate and definition versions, UTC signal-confirmation timestamp, dataset SHA-256 fingerprint, explicit long/short side, validated structural stop, versioned stop resolver, and policy snapshot. The outcome result retains these timing and provenance references so later persistence can reproduce the evaluation. M12 geometric definitions do not imply a trade side or structural stop. The evaluator must validate stop placement against the entry price when entry is known.

Outcome statuses are success, failure, expired, and inconclusive. This contract does not determine those outcomes; M13.2 owns the deterministic event/candle evaluation rules.

Outcome records are separate from candidate lifecycle records. They must not mutate candidate status or transition history.

## Validation boundary

All timestamps are required UTC timestamps. Prices and rates must be finite; execution cost assumptions must be non-negative. Dataset fingerprints are 64-character hexadecimal SHA-256 digests. Strategy parameters must be a JSON object, not an array or scalar.

The domain package must remain independent of HTTP, PostgreSQL, provider SDKs, and worker process details.
