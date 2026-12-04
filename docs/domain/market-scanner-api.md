# Market scanner API

## Endpoint

`GET /api/v1/market/scanner` returns a bounded, read-only page of canonical venue instruments.

### Filters

- `q`: case-insensitive substring search across base/quote asset names and symbols, and venue symbol.
- `chain_id`: canonical base asset chain.
- `asset_kind`: native, token, fiat, or other.
- `venue`: canonical venue code.
- `market_type`: spot, perpetual, or future.
- `status`: active, inactive, or delisted.
- `provider_id` + `timeframe`: optional pair used to scope coverage/freshness aggregation.
- `limit`: 1–100; defaults to 50.
- `cursor`: opaque keyset cursor returned by the previous page.

### Response

The response includes canonical base/quote asset identities, venue and instrument metadata, exact-decimal trading increments, provider coverage count, candle count, and latest observed candle time when available.

Pagination is keyset-based on stable instrument UUID ordering. It is bounded and does not expose SQL offsets. Search results are not a ranking and do not infer quality from ticker similarity.

## Safety and limitations

- The endpoint is read-only; discovery and identity approval remain separate workflows.
- No provider network calls are made by a scanner request.
- Missing coverage is represented by zero counts and a null freshness timestamp.
- Provider and timeframe filters must be supplied together.
- The API returns a generic validation error and does not expose SQL or database details.
