# XLSX export artifact reconciliation

## Purpose

Define a conservative recovery boundary for local XLSX export artifacts after worker interruption, process termination, or an ambiguous PostgreSQL commit. Reconciliation must never delete an artifact that a committed `available` export references, and must not race a live worker that has written an artifact but has not yet committed its metadata.

This document defines the inventory and deletion contract. The first implementation increment is read-only: it classifies filesystem entries and database references without deleting or modifying anything.

## Artifact classes

The local artifact root contains two classes of files:

- Published artifacts: canonical UUIDv4 storage keys with the `.xlsx` suffix. Their keys are opaque and are referenced by `cip.backtest_exports.storage_key` only after the export becomes `available`.
- Temporary write files: hidden files named `.<uuid>.tmp`, created by the storage adapter while streaming a new artifact. They are not published metadata and may belong to an in-progress `Put` call.

The worker staging directory is separate. Its generated workbook names follow `<export-id>-<job-id>-<nonce>.xlsx`. Staging files are not durable artifacts and may be in active use by a worker.

Unknown filenames, directories, symlinks, non-regular files, malformed UUIDs, and unexpected extensions are never candidates for automated deletion. The inventory reports them as ignored/unsupported entries.

## Inventory classifications

A read-only inventory reports bounded counts and per-entry classifications:

- `referenced_available`: a canonical published artifact whose storage key is referenced by an `available` export row.
- `orphan_candidate`: a canonical published artifact with no matching available export reference.
- `missing_referenced_artifact`: an `available` export row whose referenced file is absent.
- `stale_temp_candidate`: a storage temporary file older than the configured grace period.
- `staging_candidate`: a recognized staging workbook older than the configured grace period.
- `ignored_entry`: an entry that does not match a supported regular-file naming contract.

Inventory must use bounded directory iteration and bounded database keyset/batch reads. It must not reconstruct backtest results or open workbook contents. It reports exact key, size, modification time, and classification; it must never expose absolute paths through an HTTP API.

## Safety invariants

1. Inventory is read-only. No delete, rename, chmod, or metadata mutation is permitted.
2. Only exact canonical filenames are classified as published/temp/staging candidates.
3. A published artifact referenced by any `available` export row is never an orphan.
4. A database reference is authoritative only when export status is `available`; queued/running/failed rows must not reference a published artifact under the current metadata contract.
5. A file's age is not sufficient proof that it is safe to delete. A worker may be slow, paused, or between filesystem publication and PostgreSQL commit.
6. The later deletion phase must re-check database references and worker/queue activity immediately before deletion, use a configurable grace period, and be idempotent.
7. Ambiguous commit outcomes must be handled conservatively: retain files until the database can be queried and a subsequent inventory confirms they are unreferenced beyond the grace period.
8. Reconciliation never follows symlinks and never recursively traverses directories outside the configured storage/staging roots.
9. Every scan is bounded by maximum entries, maximum elapsed time, and context cancellation. Hitting a bound returns an incomplete inventory, not a success-shaped partial result.

## Deletion phase prerequisites

Automated deletion is intentionally excluded from the read-only inventory increment. Before enabling it, implementation must provide:

- a complete, bounded snapshot of available storage-key references;
- a way to establish that a staging file's queue job is not currently running under a live lease;
- a minimum age/grace policy that exceeds expected publication/worker interruption windows and is configurable;
- a second reference/activity check immediately before deletion;
- explicit dry-run as the default operational mode;
- structured audit output with counts and stable reason codes;
- tests for active worker races, ambiguous commit, missing files, malformed names, symlinks, permission failures, cancellation, and repeated runs.

No deletion is allowed when the database is unavailable, the scan is incomplete, a reference query fails, or a file changes between inspection and deletion.

## Operational boundary

The read-only inventory is an internal maintenance capability, not a public endpoint and not an automatically scheduled task. It must not run on application startup. Operators invoke it deliberately through `go run ./apps/export-inventory --storage-dir <path> --staging-dir <path>` with `CIP_DATABASE_URL` configured. The command emits JSON and exits non-zero when the scan is incomplete. It never deletes, renames, chmods, or updates metadata. Retention of valid available exports and any destructive orphan cleanup are deferred to M19 operational hardening; neither is required to close M13.
