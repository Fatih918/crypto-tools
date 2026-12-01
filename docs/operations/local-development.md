# Local development

## Requirements

- Go 1.24 or newer (the module declares Go 1.24).
- PostgreSQL is optional when running the API without database-backed features. If CIP_DATABASE_URL is set, PostgreSQL must be reachable at startup.
- Docker is not required for unit tests or local API startup without a configured database.

## Run the API

Copy \`.env.example\` to \`.env\` if you want a local reference, then export the variables in your shell. The application reads environment variables directly; it does not load \`.env\` files implicitly.

\`\`\`sh
go run ./apps/api
\`\`\`

Default bind address: \`127.0.0.1:8080\`.

## Database configuration

Set \`CIP_DATABASE_URL\` to enable PostgreSQL. The pool defaults to 10 maximum and 1 minimum connection. Override these with \`CIP_DATABASE_MAX_CONNS\` and \`CIP_DATABASE_MIN_CONNS\`. Startup connectivity verification is bounded by \`CIP_DATABASE_HEALTH_TIMEOUT\` (default \`3s\`).

When the database URL is configured, startup fails if PostgreSQL cannot be reached. The pool is shared for the process lifetime and closed after graceful HTTP shutdown. When no URL is configured, the API runs without a database dependency and logs a warning.

## Endpoints

- \`GET /healthz\`: process liveness; independent of database state.
- \`GET /readyz\`: readiness; checks PostgreSQL with a bounded ping when configured.

Both endpoints return JSON and a \`X-Request-ID\` response header. A failed database readiness check returns HTTP 503.

## Quality checks

\`\`\`sh
gofmt -w apps internal
go test ./...
go test -race ./...
go vet ./...
\`\`\`

No external service or Docker is needed for these checks.
