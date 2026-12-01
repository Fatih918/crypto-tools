# PostgreSQL operations

PostgreSQL is the platform's primary durable relational store. Go services access it through the platform database adapter and a bounded pgxpool connection pool.

## Local configuration

Set `CIP_DATABASE_URL` in the local environment:

    postgres://cip:change-me@127.0.0.1:5432/crypto_intelligence?sslmode=disable

The URL is optional only while running API routes that do not depend on persisted data. Once configured, PostgreSQL must be reachable during startup. Do not commit real credentials. Production deployments must use managed secrets and TLS (`sslmode=verify-full` with an explicitly configured trusted CA).

Pool settings:

- `CIP_DATABASE_MAX_CONNS`: maximum connections (default 10).
- `CIP_DATABASE_MIN_CONNS`: minimum connections (default 1; must not exceed maximum).
- `CIP_DATABASE_HEALTH_TIMEOUT`: bounded startup ping timeout (default 3s).

## Connection lifecycle

- Create one pool per process; do not create a pool per request.
- Verify connectivity during startup with a bounded ping timeout.
- Close the pool during graceful shutdown, after the HTTP server stops accepting and draining requests.
- Pass request/job contexts to database operations; never use context.Background() inside repository methods.
- Keep pool limits explicit and conservative. Increase them only after measuring database saturation and request concurrency.
- Use parameterized queries. Never interpolate user-controlled values into SQL.
- Keep transaction boundaries inside the application operation that owns the consistency requirement.

## Readiness and liveness

- `/healthz` reports process liveness and does not depend on PostgreSQL.
- `/readyz` performs a bounded database ping when a database URL is configured and returns HTTP 503 on failure.
- If no database URL is configured, readiness currently covers only the process because no database-backed routes are enabled yet.

## Migrations

Configure `CIP_DATABASE_URL` and run `make migrate` as a separate deployment step before rolling out code that depends on a new schema. The command applies embedded, versioned SQL migrations under a PostgreSQL advisory lock. Each migration and its SHA-256 ledger record commit atomically. The API never runs DDL automatically at startup.

Applied migrations are immutable. Add a new version for every schema change. Down files are manual rollback instructions; destructive operations require a verified backup and explicit approval.

## Operational checks

Monitor pool acquisition wait time, total/idle connections, query latency, transaction duration, errors, and database availability.
