# Binance Spot ingestion runner

The `apps/ingest` executable is a bounded, one-shot runtime entry point for the first real market-data provider. It uses the shared provider HTTP client, retry policy, per-provider rate limiter, provider registry, existing ingestion service, and PostgreSQL repository.

It does not run continuously, schedule jobs, discover instruments, or infer exchange mappings. Run it explicitly for one instrument/timeframe after that instrument exists in the CIP database.

## Required environment

- `CIP_DATABASE_URL`: PostgreSQL connection URL.
- `CIP_INGEST_INSTRUMENT_ID`: existing canonical CIP instrument UUID.
- `CIP_INGEST_BINANCE_SYMBOL`: explicit Binance Spot symbol for that instrument (for example `BTCUSDT`).
- `CIP_INGEST_TIMEFRAME`: supported Binance interval (for example `1h`).

## Optional environment

- `CIP_BINANCE_BASE_URL`: public market-data origin; defaults to `https://data-api.binance.vision`.
- `CIP_INGEST_PAGE_SIZE`: 1–999, defaults to 500. The upper bound reserves one Binance lookahead row.
- `CIP_INGEST_MAX_PAGES`: 1–1000, defaults to 10. The runner stops with an explicit page-limit error if more history remains; rerunning resumes from the durable cursor.

The shared platform configuration also applies, including database pool settings and log level.

## Execution

From the repository root, run:

```sh
go run ./apps/ingest
```

The runner exits after one bounded ingestion attempt. Candle batches and continuation cursors are persisted transactionally by the existing market-data repository. It does not require Binance credentials and does not access account or trading endpoints.

## Safety and limitations

- No automatic background schedule or unbounded backfill.
- One explicit instrument-to-symbol mapping per invocation.
- Instrument identity must already exist in CIP; the runner does not create assets, venues, or instruments.
- Public Binance rate limits still apply. Requests are paced conservatively and use the shared bounded retry policy.
- Bind the API and database to trusted local infrastructure; this runner is an operator command, not a public endpoint.
