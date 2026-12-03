# Product distribution and deployment direction

## Decision

CIP is a hybrid, web-first product. The browser-based web application is the primary client. A Windows desktop executable is planned as a later distribution option, after the web experience and core research workflows are stable.

## Architecture constraints

- There is one Go modular-monolith backend and one set of domain services.
- Web and desktop clients consume the same versioned API contracts.
- Python computation remains behind the existing Go-managed durable job queue and worker supervisor.
- PostgreSQL remains the system of record.
- Desktop must not embed a second implementation of business rules or connect directly to internal database tables.
- The initial deployment target remains local-first. Remote access and cloud extensions are optional.
- The desktop framework, installer, auto-update mechanism, and local service packaging are intentionally deferred.

## Delivery sequence

1. Finish backend foundation and operational reliability.
2. Build and stabilize the Next.js web application.
3. Validate the end-to-end local-first product workflows.
4. Add a Windows desktop client that reuses the same backend and contracts.
5. Add optional remote/cloud deployment capabilities where justified.

## Desktop acceptance boundary

The desktop milestone must define ownership and lifecycle for the local API, worker, database, configuration, secrets, data directory, upgrades, backups, logs, and shutdown. It must also define whether these services are bundled, installed separately, or run externally. These decisions are not prerequisites for M7 or M8.

## Rationale

Web-first minimizes duplicated UI and release work while preserving a path to desktop distribution. A shared backend avoids divergent behavior and keeps local-first operation compatible with both clients.
