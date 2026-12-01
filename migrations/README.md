# Database migrations

Executable PostgreSQL migrations are embedded in `internal/platform/database/migrations` and applied by the standalone `apps/migrate` command. The API never runs DDL during startup.

## Run

Configure `CIP_DATABASE_URL`, then execute:

    make migrate

The command verifies database connectivity, obtains a PostgreSQL advisory lock, creates the `cip.schema_migrations` ledger when needed, and applies pending `*.up.sql` files in ascending version order. Each migration and its ledger entry commit in one transaction.

## Naming and immutability

Use monotonically increasing, zero-padded versions:

    000001_description.up.sql
    000001_description.down.sql

Rules:
- A version is immutable after it has been applied in a shared environment.
- The runner stores a SHA-256 checksum and rejects a changed applied migration.
- Only `*.up.sql` files are executed automatically. Down files are reviewed rollback instructions and must be executed manually.
- Prefer additive changes and expand/migrate/contract for breaking changes.
- Destructive rollback requires a verified backup and an explicit recovery decision.
- Use UTC for persisted timestamps and explicit numeric precision for financial values.
- Never use floating-point types for balances, prices, fees, or PnL; use NUMERIC with domain-appropriate precision.
- Add indexes based on query patterns and validate expensive changes against representative data.

## Concurrency and failure behavior

- A session-level PostgreSQL advisory lock serializes migration runners.
- Each migration is atomic with its ledger insert; a failed migration is rolled back and remains pending.
- Re-running the command is safe: already-applied versions are skipped after checksum verification.
- Do not edit an applied migration. Add a new version instead.
