# Market data foundation

## Identity boundaries

An asset is a canonical economic identity. An instrument is a venue-specific tradable market built from a base and quote asset. A venue is the marketplace; a provider is the data/API source. These identities are deliberately separate.

- Asset symbols are labels, not primary identities.
- Token identity uses a chain identifier plus a chain-normalized contract address. The ingestion adapter is responsible for chain-specific address normalization before persistence; this schema does not lowercase addresses because some chains use case-sensitive encodings.
- Assets without on-chain contracts are linked through explicit provider mappings and must not be deduplicated by ticker alone.
- Instrument identity is venue + market type + venue symbol. Provider instrument IDs are maintained separately as mappings.
- Provider mappings are unique within a provider namespace, not globally.

## Candle storage

cip.market_candles stores provider observations. The uniqueness key is instrument + provider + timeframe + open timestamp, allowing multiple providers to report the same candle without silently overwriting one another.

Prices and quantities use PostgreSQL NUMERIC(38,18) at persistence boundaries. Raw values must not be rounded through binary floating point before storage. The Python computation layer may convert to numeric arrays only under an explicit precision policy.

The database enforces:
- non-negative OHLCV and optional quote volume/trade count
- high/low consistency with open and close
- positive interval duration and close time after open time
- close time no later than the declared interval end
- a single observation per provider/instrument/timeframe/open-time key
- a SHA-256-sized source payload hash when supplied

is_final is independent from quality_status. A candle can be structurally valid but still provisional. Provisional candles must not be used as closed historical bars by downstream research unless the caller explicitly requests them. A quality status of rejected preserves the observation for audit but excludes it from trusted datasets.

## Incremental ingestion

market_data_sync_cursors stores opaque provider continuation tokens and the last successfully committed candle open time per provider/instrument/timeframe. Cursor advancement must happen in the same database transaction as the corresponding candle upserts; otherwise a crash can skip data.

Candle upserts must be idempotent on the declared uniqueness key. Reprocessing the same provider observation must not create duplicate rows. A provider correction may update that provider's observation, but must not overwrite another provider's observation. Finality must be monotonic: once a candle is final, a later provisional response must not downgrade it.

## Coverage metadata

market_data_coverage records the observed first/last candle and count per provider/instrument/timeframe. It is a coverage summary, not proof of gap-free data. Gap detection must compare expected interval boundaries against actual timestamps and report missing intervals separately.

Coverage updates and candle writes should be committed atomically. candle_count represents stored observations for that provider/instrument/timeframe, not distinct canonical candles across all providers.

## Non-goals for this schema increment

This migration does not implement provider-specific ingestion adapters, cursor orchestration, gap repair, retention, or data quality scoring. Those are application behaviors to be introduced with repository contracts and ingestion services.


## Read and coverage queries

Repository reads are provider-scoped: a query must identify one provider, instrument, and timeframe. Candle ranges use a half-open interval `[from, to)`, return ascending open timestamps, and are bounded to 1,000 rows (500 by default). Rejected observations are excluded; provisional observations are included unless the caller requests final candles only.

Sync cursor and coverage lookups return no record when that provider/instrument/timeframe has not been ingested yet. Coverage remains an aggregate summary and must not be interpreted as proof that every interval exists.

Fixed-interval gap scans use UTC epoch-aligned boundaries and a half-open range. They return missing open timestamps, including timestamps whose only stored observation is rejected. Each scan is capped at 10,000 expected intervals to prevent unbounded database work. Calendar intervals such as months are not supported by this fixed-seconds gap scanner.


## Ingestion orchestration

The market-data ingestion service depends on a capability-checked historical candle source and a persistence interface. Provider adapters normalize their vendor payloads into the canonical candle contract; provider-specific cursor tokens remain opaque to the service.

An ingestion request is scoped to one provider (from the source descriptor), instrument, and timeframe. The service loads the persisted cursor, requests bounded pages, validates page metadata and candle identity/order, then commits each non-empty page through the transactional candle repository. Candle upserts and that page's continuation cursor are committed in one transaction. A later provider or storage failure leaves earlier committed pages resumable from their last cursor.

Page size is bounded by the provider pagination contract. A run processes at most 100 pages by default (maximum 1,000); reaching the page limit returns an explicit continuation error while preserving the last committed cursor. Empty pages that claim more data, repeated continuation tokens, malformed page metadata, and out-of-scope candles are rejected. A terminal empty page may clear a stale continuation cursor without modifying candle rows.

The orchestrator does not add another retry loop: transient transport retry and rate limiting remain the responsibility of the shared provider HTTP client. It does not schedule background jobs, choose providers, or merge observations across providers.

## Candle quality validation

The ingestion boundary runs deterministic structural quality checks before persisting each page. Decimal OHLCV values are parsed and compared without binary floating-point conversion; OHLC relationships, non-negative quantities, interval-aligned open timestamps, and strictly increasing candle timestamps are checked.

Missing fixed intervals are reported as warnings and counted, not fabricated or automatically rejected. A gap can represent absent provider history or a period without observations; repair policy belongs to a later coverage/reconciliation workflow. Existing provider quality labels are preserved: suspect observations remain suspect and rejected observations remain auditable. Structural errors stop the current page before its candle rows or cursor are committed.

This validator intentionally does not invent statistical anomaly thresholds or claim cross-provider consensus. Those checks require explicit baselines, venue semantics, and provider comparison policies.
