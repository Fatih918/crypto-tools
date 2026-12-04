# Provider integration foundation

## Boundary

Provider-specific APIs, identifiers, payloads, and transport behavior stay inside adapters. Domain and application code depend on normalized capabilities and provider descriptors, not vendor SDKs.

## Capability vocabulary

The initial capability vocabulary is:
- `asset.discovery`
- `instrument.discovery`
- `market.candles.history`
- `market.snapshot.latest`
- `market.orderbook`
- `asset.token_metadata`

A provider advertises only capabilities it can actually fulfill. An unsupported capability must return an explicit `ErrUnsupportedCapability`; it must not return an empty successful result.

Capability-specific request and response contracts will be introduced with the market-data milestone so their semantics can be designed alongside canonical asset, instrument, and candle models.

## Adapter lifecycle

Every adapter exposes a stable descriptor (ID, display name, version, supported capabilities), a bounded health-check operation, and a close operation. The application owns adapter construction and registration. The registry owns registered adapter shutdown; it does not construct adapters or read provider credentials.

The registry rejects invalid descriptors and duplicate IDs, returns descriptors in deterministic ID order, and closes adapters once when the registry is shut down. Callers must stop in-flight provider operations before closing the registry.\n\nThe `internal/provider/contracttest` package provides a reusable test verifier for adapter implementations. It checks descriptor validity and stability, compares the advertised descriptor with the expected contract, performs a bounded health check, and closes the adapter during test cleanup. Provider fixtures are deterministic local test data; contract tests must not call public provider APIs or require credentials.

## Errors and retry policy

Provider errors use stable codes and retain the underlying cause. The `Retryable` flag is a provider adapter's classification hint, not an instruction to retry indefinitely. `RetryAfter` is optional and must be bounded by the orchestration layer. Rate limiting and retry/backoff are implemented by the shared provider HTTP transport. Pagination uses provider-neutral `PageRequest` and generic `Page[T]` contracts: the initial cursor is empty, cursors remain opaque to callers, and adapters translate provider-specific page tokens internally. Page limits are bounded (1–1000), and continuation metadata must be consistent (`HasMore` requires a next cursor; a final page must not expose one). The abstraction does not fetch pages automatically or retain all results; orchestration controls traversal and resource limits.

## Security

Credentials are injected into adapter constructors by the application configuration boundary. They must never appear in descriptors, logs, errors, or persisted provider metadata. Do not store raw credentials in provider registry state.


## Asset discovery contract

Providers advertising `asset.discovery` implement the capability-specific `AssetDiscoveryAdapter`. Discovery returns normalized `AssetCandidate` values with provider-scoped external IDs; candidates are not canonical catalog records and must pass through identity resolution before persistence or merging.

The request supports a bounded text query, optional chain filter, and the shared opaque-cursor pagination contract. A response must contain no more than the requested limit, valid continuation metadata, and no duplicate external IDs within one page. The adapter must honor context cancellation and must not silently return an empty success for unsupported capabilities.

Provider adapters normalize chain-specific contract addresses before returning candidates. The shared contract preserves the normalized address and never lowercases it. Ticker symbols and names are descriptive fields, not identity keys. Discovery contract tests use deterministic local fixtures and never require provider credentials or public network access.

M9.2 defines the contract only; concrete exchange adapters, discovery orchestration, durable provider mappings, and canonical identity resolution remain later increments.


## Instrument discovery contract

Providers advertising `instrument.discovery` implement the capability-specific `InstrumentDiscoveryAdapter`. Discovery returns normalized venue listings with provider-scoped external instrument IDs, venue symbols, market type, trading status, and provider-scoped external base/quote asset references. Base/quote references must be resolved through asset identity resolution before canonical instrument persistence; venue symbols are not canonical asset identities.

Requests use bounded query and venue/market/asset filters plus the shared opaque-cursor pagination contract. Candidate validation enforces supported market/status values, distinct base and quote references, positive exact-decimal price/quantity increments, bounded metadata, page limits, continuation consistency, and no duplicate external instrument IDs within a page. Decimal increments remain strings to avoid floating-point precision loss.

The existing `cip.instruments` and `cip.instrument_provider_mappings` schema is the persistence boundary. M9.4 defines the provider contract only; it does not perform provider network calls or mutate canonical records/mappings.
