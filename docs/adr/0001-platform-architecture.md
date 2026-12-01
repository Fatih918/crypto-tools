# ADR-0001: Platform architecture

- **Status:** Accepted
- **Date:** 2026-12-01
- **Scope:** CIP v1 architecture baseline

## Context

CIP must discover cryptocurrency assets across integrated providers, retain historical market data, assess asset risks, calculate technical indicators, detect chart patterns, execute reproducible backtests, support strategy research, and provide paper trading. It must run locally on constrained hardware while allowing optional cloud extensions.

## Decisions

1. **Asset coverage:** discover all assets exposed by configured providers and supported networks. Coverage is explicitly bounded by provider/network support, rate limits, and available historical depth.
2. **Deployment:** hybrid, local-first. The local installation must remain useful without cloud services. Cloud capabilities are optional extensions.
3. **Product scope:** both coin/market intelligence and quantitative technical research.
4. **Backend:** Go modular monolith. Keep domain boundaries explicit; do not split into microservices without measured operational need.
5. **Quantitative computation:** isolated Python workers for numerical workloads and research algorithms. Go owns application orchestration and durable job lifecycle.
6. **Frontend:** Next.js + TypeScript.
7. **Persistence:** PostgreSQL as the primary transactional and historical store. Evaluate TimescaleDB only when measured workload justifies it.
8. **Initial asynchronous execution:** PostgreSQL-backed durable jobs. Add Redis or a broker only when throughput/latency requirements justify it.
9. **Backtest reporting:** generate real Excel Open XML workbooks (.xlsx), not CSV renamed as .xlsx. Use Python openpyxl in the report-export component.
10. **Execution safety:** paper trading is in scope; live order execution is not part of the initial foundation.

## Consequences

- Provider adapters isolate vendor-specific APIs and data models.
- Data provenance and coverage metadata are first-class.
- Python worker contracts must be versioned and validated.
- Backtest outputs must be reproducible from strategy version, dataset identity, and execution assumptions.
- Local resource limits require bounded concurrency, incremental ingestion, and explicit retention policies.
- XLSX generation is a reporting concern and must not be coupled to simulation internals.

## Non-goals

- Guaranteeing discovery of every token that exists on every blockchain.
- Guaranteeing that a token is safe or that a backtest predicts future returns.
- Microservices, Kubernetes, Kafka, or mandatory cloud infrastructure in the initial release.
- Live exchange trading in the foundation phase.
