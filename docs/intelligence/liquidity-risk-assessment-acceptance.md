# Liquidity risk assessment integration acceptance

## Purpose

This PostgreSQL integration test verifies the complete M10.8 application path using persisted market data rather than in-memory mocks:

1. Create canonical asset, quote asset, venue, and venue instrument fixtures.
2. Persist two final candles with quote volume and trade-count observations.
3. Construct the existing `LiquidityWindowService` over the real market-data repository.
4. Construct the existing append-only risk snapshot repository over a PostgreSQL transaction.
5. Execute `LiquidityRiskAssessmentService.Create`.
6. Verify exact quote-turnover and trade-count totals, freshness, complete assessment status, and a successful snapshot read-back with matching SHA-256.

The snapshot transaction is rolled back after the read-back so the test does not leave append-only risk snapshots behind. Market-data fixtures are cleaned up after the test.

## Run locally

Configure `CIP_TEST_DATABASE_URL` for a disposable/local CIP PostgreSQL database whose schema can be migrated by the test user. Do not share or commit credentials.

Apply migrations and run:

```powershell
go test ./internal/application/intelligence -run TestLiquidityRiskAssessmentServicePostgresIntegration -count=1 -v
```

If `CIP_TEST_DATABASE_URL` is not set, Go skips this integration test; ordinary unit tests still run.

## Acceptance assertions

- Persisted candles are read through the production market-data repository.
- Quote turnover is exactly `125.25`; trade count total is exactly `30`.
- Freshness is `fresh` under the explicit test policy.
- Risk evaluation is `complete` under the explicit test policy and fixture evidence.
- Snapshot read-back verifies the canonical payload digest and returns the same SHA-256 as creation.

## Boundaries

This is a bounded integration test, not a public HTTP workflow, live exchange fetch, broad asset/instrument identity resolver, load test, or proof of on-chain liquidity. The source provenance, capability declaration, freshness thresholds, severity policy, and risk policy are explicit test inputs. The fixture does not represent real market data.
