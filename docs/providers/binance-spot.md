# Binance Spot public market-data adapter

## Scope

The adapter uses Binance's public market-data REST host (`https://data-api.binance.vision`) and does not require an API key. It implements the existing historical-candle source contract only; it does not place orders, access account data, or implement trading.

## Configuration

Construct a shared `provider.HTTPClient` with a bounded retry policy and provider rate limiter, then create `binance.NewSpotAdapter` with:
- the HTTP client,
- an HTTPS origin (defaults to the public market-data host),
- an explicit map of CIP instrument IDs to Binance symbols.

Instrument-to-symbol mapping is deliberately injected. The adapter does not infer canonical asset or instrument identity from ticker strings.

## Candle mapping

- Binance `GET /api/v3/klines` maps to the existing `marketdata.Candle` contract.
- Numeric values remain decimal strings; no float conversion is used.
- Timestamps are interpreted as milliseconds and normalized to UTC.
- Candle IDs are deterministic for provider/instrument/timeframe/open-time.
- Each source kline is SHA-256 hashed for provenance.
- The current candle is marked provisional until its exchange close timestamp has passed.
- Pagination uses an opaque cursor encoded from the next `startTime`.
- The adapter requests one lookahead row to determine whether another page exists, while returning no more than the caller's requested limit. Its requested limit is therefore bounded below Binance's 1,000-row maximum.

The existing ingestion service remains responsible for quality validation, durable cursor state, and transactional persistence.

## Limitations

This is the first provider adapter, not complete exchange catalog synchronization. Asset discovery, exchange-info filters, automated instrument mapping, ticker snapshots, order books, WebSocket streams, and trading/account endpoints are out of scope. A caller must supply the instrument-symbol map.

The adapter intentionally rejects monthly candles because the current market-data schema uses fixed interval seconds.