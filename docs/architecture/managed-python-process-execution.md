# Managed Python process execution

Go starts a fresh Python worker subprocess for each claimed job. The first implementation intentionally uses one process per job to isolate crashes, malformed protocol output, and interpreter state; persistent worker pools are deferred until throughput measurements justify them.

## Process contract

- The executable and arguments are explicit configuration; defaults are `python3 -m cip_compute.worker`.
- The Go executor serializes one validated `cip.job.v1` envelope and closes stdin after the frame.
- The worker must emit exactly one newline-terminated `cip.result.v1` frame on stdout.
- Stdout is bounded by the configured frame limit (8 MiB by default); stderr is captured with a separate 64 KiB cap.
- The returned result is validated against the dispatched job UUID before it can be persisted.
- Context cancellation terminates the subprocess through Go's `exec.CommandContext`.
- Python receives no PostgreSQL connection or provider credentials from this package.

This increment supplies a bounded subprocess execution primitive. Queue polling, lease heartbeats, cancellation acknowledgement, retry persistence, and restart reconciliation are wired in the next supervisor increment.
