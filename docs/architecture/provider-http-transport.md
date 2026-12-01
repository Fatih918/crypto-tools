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

## HTTP transport

Provider adapters should use the shared `provider.HTTPClient` rather than constructing independent retry loops. The client applies a 10-second timeout when the supplied `http.Client` has no timeout; an explicitly configured positive timeout is preserved.

The default retry policy allows at most three attempts with exponential backoff from 200 ms to a 2-second cap. The policy validates a maximum of five attempts. Automatic retries are restricted to bodyless `GET`, `HEAD`, and `OPTIONS` requests. Requests with bodies and other methods are sent once to avoid replaying potentially non-idempotent operations.

The transport retries network failures and HTTP 408, 429, 500, 502, 503, and 504 responses. It honors both delta-seconds and HTTP-date `Retry-After` values, bounded by the configured maximum delay. Waiting is context-aware; cancellation stops the retry loop immediately.

Non-2xx responses are returned with a typed `ProviderError`. When a response is returned, the caller remains responsible for closing its body. Intermediate retry responses are drained up to 32 KiB and closed before the next attempt. The transport does not log request headers, credentials, or response bodies.

A provider may attach a `provider.RequestLimiter` through `NewHTTPClientWithLimiter`. The built-in token bucket is owned by one provider adapter, starts with a bounded burst, refills at a configured interval, and waits in a context-aware manner. The same limiter is consulted before every outbound attempt, including retries. Configure a separate limiter instance for each provider; do not share one instance across providers with different quotas.

Pagination, metrics, and provider fixtures remain separate M4 increments.

## Errors and retry policy

Provider errors use stable codes and retain the underlying cause. The `Retryable` flag is a classification hint, not an instruction to retry indefinitely. `RetryAfter` is optional and bounded by the transport or orchestration policy. Callers must not add an unbounded outer retry loop around the shared transport.

## Security

Credentials are injected into adapter constructors by the application configuration boundary. They must never appear in descriptors, logs, errors, or persisted provider metadata. Do not store raw credentials in provider registry state.
