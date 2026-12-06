# Risk Assessment API acceptance

This is a bounded local end-to-end smoke test for M10.7.5. It verifies that the Go API can persist and retrieve an immutable risk-assessment snapshot through PostgreSQL.

## Preconditions

- PostgreSQL is running and the dedicated CIP database is reachable.
- CIP_DATABASE_URL is set in the current PowerShell session. Do not paste or commit its value.
- The database contains the canonical BTC asset seeded by the existing market-data foundation: 10000000-0000-4000-8000-000000000001.
- Run commands from the repository root.

If your local asset ID differs, pass it to the acceptance script with -AssetId.

## 1. Apply migrations

CIP_DATABASE_URL must already be set securely in the current session. Then run:

```powershell
go run ./apps/migrate
```

Expected output:

```text
database migrations are up to date
```

Do not edit previously applied migration files.

## 2. Start the API

In a second PowerShell terminal, set the same CIP_DATABASE_URL without printing it, then:

```powershell
$env:CIP_HTTP_ADDR = "127.0.0.1:18080"
go run ./apps/api
```

The API must start without a database initialization error. Keep this terminal running.

## 3. Run the HTTP acceptance script

In the repository root, from a third PowerShell terminal:

```powershell
.scriptsacceptanceisk-assessment-api.ps1
```

If the local canonical BTC asset uses another ID:

```powershell
.scriptsacceptanceisk-assessment-api.ps1 -AssetId "YOUR-CANONICAL-ASSET-UUID"
```

The script creates a fresh assessment UUID for each run. It verifies:

1. POST returns 201 and an insufficient_data snapshot for the deliberately empty evidence fixture.
2. GET returns the persisted snapshot and exactly the same SHA-256 digest.
3. Repeating POST with the same ID returns 409.
4. Reading a fresh unknown ID returns 404.

Expected final line: M10.7.5 HTTP acceptance passed.

The created snapshot is intentionally retained because assessment snapshots are append-only. Record the printed assessment ID and digest in the acceptance notes if this run is being used as a milestone sign-off.

## Scope and limitations

- This verifies the API → application service → PostgreSQL repository → API read path against the local database.
- The empty-evidence fixture must remain insufficient_data; it is not a meaningful coin risk evaluation and must not be interpreted as a safety verdict.
- Integrity-failure mapping is covered by handler/repository tests. This script does not disable database triggers or mutate append-only rows to simulate tampering.
- 503 service-unavailable behavior is covered by handler construction without configured dependencies; this script intentionally does not stop/reconfigure the running API.
- This is a bounded local smoke test, not historical-data coverage, load testing, or production readiness.
