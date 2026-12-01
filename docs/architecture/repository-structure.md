# Repository structure

The repository is a monorepo so API, worker contracts, frontend, migrations, and architecture documentation can evolve together.

```text
crypto-tools/
├── apps/
│   ├── api/                    # Go API entrypoint and transport wiring
│   ├── web/                    # Next.js application
│   └── worker/                 # Python worker entrypoint
├── internal/                   # Go-only application/domain packages
│   ├── asset/
│   ├── market/
│   ├── provider/
│   ├── intelligence/
│   ├── technical/
│   ├── pattern/
│   ├── backtest/
│   ├── strategy/
│   ├── papertrading/
│   ├── reporting/
│   └── platform/
├── computation/                # Python computation package
│   ├── indicators/
│   ├── patterns/
│   ├── backtesting/
│   ├── strategies/
│   └── reporting/
├── contracts/
│   ├── api/
│   └── jobs/
├── migrations/
├── configs/
├── deployments/
│   ├── local/
│   └── cloud/
├── docs/
│   ├── adr/
│   ├── architecture/
│   ├── domain/
│   ├── operations/
│   └── roadmap/
└── tests/
    ├── contract/
    ├── integration/
    ├── fixtures/
    └── performance/
```

## Dependency rules

- `apps/api` wires dependencies; domain packages do not import transport packages.
- Go domain/application code must not import Python implementation details.
- Python computation consumes versioned contracts and does not connect directly to provider APIs.
- Provider SDKs are confined to provider adapter packages.
- Frontend types are generated from or validated against API contracts; do not duplicate undocumented wire formats.
- Database access is owned by the relevant Go persistence adapter.
- Cross-domain access goes through exported application interfaces.
- Shared contracts must remain language-neutral and versioned.

## Package naming

Use short, domain-oriented names. Avoid generic `common`, `utils`, or `helpers` packages that become dependency dumping grounds. Put reusable behavior next to the domain that owns its semantics.

## Build and tooling policy

Tool versions must be pinned in repository manifests. Keep local setup reproducible and avoid requiring Docker for every developer workflow. Container orchestration may be offered as an optional local deployment path.
