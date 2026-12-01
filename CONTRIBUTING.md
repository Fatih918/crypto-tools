# Contributing

## Engineering principles

- Keep changes scoped to one milestone and domain.
- Preserve domain boundaries documented under `docs/architecture/`.
- Add or update an ADR when changing a durable architectural decision.
- Prefer explicit interfaces and versioned contracts over implicit cross-package coupling.
- Never commit credentials, exchange secrets, personal access tokens, or local data.
- Do not claim universal asset coverage; report provider/network limitations.
- Treat all backtest results as simulations and document assumptions.

## Required quality checks

The exact commands will be added with the relevant application manifests. At minimum, pull requests must run:
- formatting and lint checks for changed languages
- unit tests
- contract tests for changed boundaries
- integration tests for persistence/provider/worker behavior where applicable
- frontend typecheck/build when frontend code changes

## Pull request expectations

Include:
- milestone and scope
- design/ADR references
- behavior changes
- tests and results
- migration/operational impact
- known limitations

Avoid unrelated refactors in milestone PRs.
