# Data and computation contracts

## Core identity model

An asset is not the same thing as a tradable instrument.

- **Asset:** a canonical economic/token identity, optionally scoped by chain and contract address.
- **Instrument:** a market listing/pair on a specific venue (for example BTC/USDT on an exchange).
- **Provider mapping:** provider-specific identifier mapped to a canonical asset or instrument.

Never assume a ticker symbol is globally unique. Asset identity should use chain + normalized contract address where applicable, or a provider-backed identity for assets without on-chain contracts.

## OHLCV contract

Each candle must identify:
- canonical instrument ID
- venue/provider ID
- timeframe and interval definition
- open timestamp in UTC
- open, high, low, close, volume
- quote volume/trade count when available
- source and ingestion timestamp
- quality/validation status

Use decimal-safe representations for prices and quantities at persistence/API boundaries. Do not silently round raw exchange values into binary floating-point storage. Python numerical code may use float arrays internally with documented conversion and precision behavior.

Candle invariants:
- high >= max(open, close)
- low <= min(open, close)
- high >= low
- volume >= 0
- timestamps align to the declared timeframe boundary
- one canonical candle per instrument/timeframe/open timestamp/source policy

Distinguish missing candles from zero-volume candles. Define whether a candle is closed/final before using it in research.

## Provider adapter contract

Adapters should expose capabilities rather than vendor-specific methods to domain consumers:
- asset discovery
- instrument discovery
- historical candles
- latest market snapshot
- optional order book
- optional token/contract metadata

Every capability declares supported networks/venues, symbols, timeframes, history limits, pagination behavior, rate limits, and data freshness. Unsupported capabilities return explicit typed errors, not fabricated empty success responses.

## Durable computation job

A job envelope includes:
- job ID and idempotency key
- job type and contract version
- requested-at timestamp
- input references (dataset, strategy, parameter set)
- bounded execution options
- trace/correlation ID

A worker result includes:
- job ID and contract version
- status and structured error (if failed)
- output artifact references
- metrics and execution metadata
- started/completed timestamps
- worker version

Workers must be safe under at-least-once delivery. Persist results idempotently and reject unsupported contract versions explicitly.

## Dataset provenance

A research dataset identity should record provider/source, venue, instrument, timeframe, UTC range, candle count, data revision policy, validation summary, and a deterministic SHA-256 fingerprint over a canonical representation.

Derived data must retain references to the exact source dataset and algorithm/version used.
