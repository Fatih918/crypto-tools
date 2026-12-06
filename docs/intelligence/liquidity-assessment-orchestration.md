# Liquidity risk assessment orchestration

## Purpose

The M10.8.4 application service composes the existing persisted-candle reader, capability-aware liquidity evidence mapper, risk evaluator, and append-only snapshot repository into one application operation.

The service accepts caller-supplied source metadata, capability declaration, freshness policy, severity policy, risk policy, asset/snapshot identifiers, and generation timestamp. It does not invent policy thresholds or provider metadata.

## Execution flow

1. Validate context, snapshot identity, asset identity, generation timestamp, and risk policy.
2. For a source declared as supporting `market_liquidity`, require the requested window provenance source ID to match the source descriptor and load the bounded persisted candle window.
3. For a source declared unsupported, skip the candle repository entirely and map explicit unsupported evidence.
4. Map quote-turnover and trade-count observations using the existing freshness, coverage, and caller-provided severity rules.
5. Pass the mapped evidence and metric assessments to the existing risk-assessment snapshot creator. The repository re-evaluates the complete policy input and persists the immutable snapshot.
6. Return both the stored snapshot and the exact liquidity mapping used to create it.

## Boundaries and limitations

- This is an application orchestration service, not a new HTTP endpoint.
- It reads persisted market data only; it does not fetch Binance or any other provider.
- It does not derive source observation timestamps from ingestion timestamps.
- The caller owns source descriptor/declaration accuracy, freshness thresholds, severity classifications, risk policy, snapshot ID, and generated timestamp.
- The caller also owns the association between the canonical asset ID and venue instrument ID; this increment does not independently resolve or verify that relationship.
- The resulting liquidity evidence represents venue-reported candle activity only, not on-chain liquidity, spread, order-book depth, holder distribution, or tokenomics.
- Unsupported capability produces unavailable evidence without loading data or fabricating zero values.
- Snapshot creation remains append-only. A duplicate snapshot ID is a conflict, not an implicit update.

## Validation

Unit tests cover supported-source composition, unsupported-source no-read behavior, provenance mismatch rejection before repository access, persistence error propagation, and context cancellation. PostgreSQL snapshot integrity and evaluator behavior remain covered by their existing repository and domain tests.
