# Database migrations

PostgreSQL schema migrations live in this directory and are applied as a deployment operation, not during API startup.

## Naming

Use monotonically increasing, zero-padded versions:

    000001_description.up.sql
    000001_description.down.sql

Rules:
- A version is immutable after it has been applied in a shared environment.
- Prefer additive changes and expand/migrate/contract for breaking changes.
- Every forward migration must have a reviewed rollback strategy.
- Avoid destructive rollback when data loss is possible; document an explicit recovery procedure instead.
- Use UTC for persisted timestamps and explicit numeric precision for financial values.
- Never use floating-point types for balances, prices, fees, or PnL; use NUMERIC with domain-appropriate precision.
- Add indexes based on query patterns and validate expensive changes against representative data.
