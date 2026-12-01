# ADR 0003: Market data identity and storage

- Status: Accepted
- Date: 2026-12-01

## Context

Market data arrives from multiple providers and venues. Tickers and provider identifiers are not globally unique, providers can disagree or correct historical observations, and provisional candles must not be confused with finalized historical bars. Backtesting also requires deterministic source provenance and safe incremental ingestion.

## Decisions

1. Separate canonical assets, venues, tradable instruments, and provider mappings.
2. Never use an asset ticker as a globally unique identity.
3. Identify on-chain assets by chain ID plus a chain-normalized contract address. Preserve chain-specific address case semantics.
4. Identify a tradable instrument by venue, market type, and venue symbol; keep provider instrument identifiers in a separate mapping table.
5. Persist each provider's candle observation independently using instrument, provider, timeframe, and open timestamp as its idempotency key.
6. Use PostgreSQL NUMERIC(38,18) for persisted prices and quantities.
7. Model candle finality separately from quality status. Finality cannot be downgraded by a later provisional observation.
8. Store opaque sync cursors per provider/instrument/timeframe. Commit cursor advancement atomically with candle persistence.
9. Store coverage summaries per provider/instrument/timeframe. Coverage metadata does not imply gap-free history.
10. Keep provider ingestion and orchestration outside the database migration; schema changes must not introduce provider SDK dependencies.

## Consequences

- Conflicting provider observations remain auditable and can be compared rather than silently overwritten.
- Consumers must select a source policy when building a dataset.
- Repository operations need transactional upsert semantics and monotonic finality handling.
- Gap detection requires explicit interval-boundary analysis.
- Decimal conversion rules must be documented at Go/Python boundaries.
