# PostgreSQL operations

PostgreSQL is the platform's primary durable relational store. Go services access it through the platform database adapter and a bounded pgxpool connection pool.

## Local configuration

Set CIP_DATABASE_URL in the local environment:

    postgres://cip:change-me@127.0.0.1:5432/crypto_intelligence?sslmode=disable

Do not commit real credentials. Production deployments must use managed secrets and TLS (sslmode=verify-full with an explicitly configured trusted CA).

## Connection lifecycle

- Create one pool per process; do not create a pool per request.
- Verify connectivity during startup with a bounded ping timeout.
- Close the pool during graceful shutdown.
- Pass request/job contexts to database operations; never use context.Background() inside repository methods.
- Keep pool limits explicit and conservative. Increase them only after measuring database saturation and request concurrency.
- Use parameterized queries. Never interpolate user-controlled values into SQL.
- Keep transaction boundaries inside the application operation that owns the consistency requirement.

## Migrations

Schema changes are versioned, reviewed SQL files. Apply migrations as a separate deployment step before rolling out code that depends on the new schema. Do not run DDL automatically from API startup. Every migration must have a forward and rollback plan, and destructive changes require a staged expand/migrate/contract rollout.

## Operational checks

Monitor pool acquisition wait time, total/idle connections, query latency, transaction duration, errors, and database availability. /healthz remains process liveness; /readyz must include database connectivity once the API wires the database adapter in the next integration step.
