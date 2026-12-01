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

The registry rejects invalid descriptors and duplicate IDs, returns descriptors in deterministic ID order, and closes adapters once when the registry is shut down. Callers must stop in-flight provider operations before closing the registry.

## Errors and retry policy

Provider errors use stable codes and retain the underlying cause. The `Retryable` flag is a provider adapter's classification hint, not an instruction to retry indefinitely. `RetryAfter` is optional and must be bounded by the orchestration layer. Rate limiting, retry/backoff, pagination, metrics, and provider fixtures are subsequent M4 increments; they are not implied by this contract package.

## Security

Credentials are injected into adapter constructors by the application configuration boundary. They must never appear in descriptors, logs, errors, or persisted provider metadata. Do not store raw credentials in provider registry state.
