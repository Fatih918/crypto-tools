# Local development

## Requirements

- Go 1.24 or newer (the module declares Go 1.24).
- PostgreSQL and Python are not required for the M2 API foundation.

## Run the API

Copy `.env.example` to `.env` if you want a local reference, then export the variables in your shell. The application reads environment variables directly; it does not load `.env` files implicitly.

```sh
go run ./apps/api
```

Default bind address: `127.0.0.1:8080`.

## Endpoints

- `GET /healthz`: process liveness.
- `GET /readyz`: process readiness. Database/provider dependency checks will be added with their adapters.

Both endpoints return JSON and a `X-Request-ID` response header.

## Quality checks

```sh
gofmt -w apps internal
go test ./...
go test -race ./...
go vet ./...
```

No external service or Docker is needed for these checks.
