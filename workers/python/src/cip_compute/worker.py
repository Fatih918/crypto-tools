"""JSON Lines worker runtime. Protocol output is written only to stdout."""

from __future__ import annotations

import json
import sys
from collections.abc import Callable, Mapping
from datetime import datetime, timezone
from typing import TextIO, Any

from .contracts import JobEnvelope, JobResult, ResultError

WORKER_VERSION = "0.1.0"
DEFAULT_MAX_LINE_BYTES = 8 * 1024 * 1024
Handler = Callable[[Mapping[str, Any]], Mapping[str, Any]]


class ComputationError(Exception):
    """A safe, typed error raised by a computation handler."""

    def __init__(self, code: str, message: str, retryable: bool = False) -> None:
        super().__init__(message)
        if not code.strip() or not message.strip():
            raise ValueError("computation error code and message are required")
        self.code = code
        self.message = message
        self.retryable = retryable


def _utc_now() -> datetime:
    return datetime.now(timezone.utc)


def _write_result(output: TextIO, result: JobResult) -> None:
    encoded = json.dumps(result.to_dict(), separators=(",", ":"), allow_nan=False)
    output.write(encoded + "\n")
    output.flush()


def run_stream(
    source: TextIO,
    destination: TextIO,
    diagnostics: TextIO,
    handlers: Mapping[str, Handler] | None = None,
    max_line_bytes: int = DEFAULT_MAX_LINE_BYTES,
) -> int:
    """Process one job envelope per line until EOF; return a process exit code."""
    if max_line_bytes < 1:
        raise ValueError("max_line_bytes must be positive")
    registered = dict(handlers or {})

    while True:
        line = source.readline(max_line_bytes + 1)
        if line == "":
            return 0
        if len(line.encode("utf-8")) > max_line_bytes:
            diagnostics.write("worker protocol: input line exceeds configured size limit\n")
            diagnostics.flush()
            return 2

        try:
            raw = json.loads(line)
            if not isinstance(raw, dict):
                raise ValueError("job envelope must be a JSON object")
            job = JobEnvelope.from_dict(raw)
        except (json.JSONDecodeError, ValueError, TypeError) as exc:
            diagnostics.write(f"worker protocol: invalid job envelope: {exc}\n")
            diagnostics.flush()
            return 2

        started_at = _utc_now()
        try:
            handler = registered.get(job.job_type)
            if handler is None:
                raise ComputationError("UNKNOWN_JOB_TYPE", "no handler is registered for this job type")
            output = handler(job.payload)
            if not isinstance(output, Mapping):
                raise ComputationError("INVALID_HANDLER_OUTPUT", "handler output must be a JSON object")
            result = JobResult(
                job_id=job.job_id,
                status="succeeded",
                started_at=started_at.isoformat(),
                completed_at=_utc_now().isoformat(),
                worker_version=WORKER_VERSION,
                output=output,
            )
        except ComputationError as exc:
            result = JobResult(
                job_id=job.job_id,
                status="failed",
                started_at=started_at.isoformat(),
                completed_at=_utc_now().isoformat(),
                worker_version=WORKER_VERSION,
                error=ResultError(exc.code, exc.message, exc.retryable),
            )
        except Exception:
            diagnostics.write(f"worker: handler failed for job {job.job_id}\n")
            diagnostics.flush()
            result = JobResult(
                job_id=job.job_id,
                status="failed",
                started_at=started_at.isoformat(),
                completed_at=_utc_now().isoformat(),
                worker_version=WORKER_VERSION,
                error=ResultError("WORKER_EXECUTION_FAILED", "computation handler failed", True),
            )

        try:
            _write_result(destination, result)
        except (TypeError, ValueError) as exc:
            diagnostics.write(f"worker protocol: result is not JSON serializable: {exc}\n")
            diagnostics.flush()
            return 2


def main() -> int:
    """Default executable entry point; applications inject handlers in-process."""
    return run_stream(sys.stdin, sys.stdout, sys.stderr)


if __name__ == "__main__":
    raise SystemExit(main())
