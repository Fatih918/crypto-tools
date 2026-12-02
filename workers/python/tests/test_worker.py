from __future__ import annotations

import io
import json
import unittest

from cip_compute.contracts import JOB_SCHEMA_VERSION
from cip_compute.worker import ComputationError, run_stream

JOB_ID = "f8e5c6e4-9e36-4d8c-9e6d-8f5fbc7d1b10"
CORRELATION_ID = "4c0b8b3d-2f8a-4f1a-9c2b-5a6d8e7f9012"


def job_line(job_type: str = "test.echo", payload: dict | None = None) -> str:
    return json.dumps({
        "schema_version": JOB_SCHEMA_VERSION,
        "job_id": JOB_ID,
        "job_type": job_type,
        "created_at": "2026-12-02T10:00:00Z",
        "correlation_id": CORRELATION_ID,
        "payload": payload or {},
    }) + "\n"


class WorkerStreamTests(unittest.TestCase):
    def test_successful_job_writes_one_json_result_line(self) -> None:
        source, destination, diagnostics = io.StringIO(job_line()), io.StringIO(), io.StringIO()
        code = run_stream(source, destination, diagnostics, {"test.echo": lambda payload: {"echo": payload}})
        self.assertEqual(code, 0)
        self.assertEqual(diagnostics.getvalue(), "")
        result = json.loads(destination.getvalue())
        self.assertEqual(result["status"], "succeeded")
        self.assertEqual(result["job_id"], JOB_ID)
        self.assertEqual(result["output"]["echo"], {})

    def test_unknown_job_type_returns_typed_failure(self) -> None:
        destination = io.StringIO()
        code = run_stream(io.StringIO(job_line("unknown.job")), destination, io.StringIO())
        result = json.loads(destination.getvalue())
        self.assertEqual(code, 0)
        self.assertEqual(result["error"]["code"], "UNKNOWN_JOB_TYPE")

    def test_handler_error_preserves_retryability(self) -> None:
        def fail(_: dict) -> dict:
            raise ComputationError("DATA_NOT_READY", "source data is not ready", retryable=True)

        destination = io.StringIO()
        run_stream(io.StringIO(job_line()), destination, io.StringIO(), {"test.echo": fail})
        result = json.loads(destination.getvalue())
        self.assertEqual(result["error"]["code"], "DATA_NOT_READY")
        self.assertTrue(result["error"]["retryable"])

    def test_invalid_input_is_fatal_and_does_not_pollute_stdout(self) -> None:
        destination, diagnostics = io.StringIO(), io.StringIO()
        code = run_stream(io.StringIO("not-json\n"), destination, diagnostics)
        self.assertEqual(code, 2)
        self.assertEqual(destination.getvalue(), "")
        self.assertIn("invalid job envelope", diagnostics.getvalue())

    def test_oversized_line_is_rejected(self) -> None:
        destination, diagnostics = io.StringIO(), io.StringIO()
        code = run_stream(io.StringIO(job_line() + " " * 100), destination, diagnostics, max_line_bytes=32)
        self.assertEqual(code, 2)
        self.assertEqual(destination.getvalue(), "")
        self.assertIn("size limit", diagnostics.getvalue())


if __name__ == "__main__":
    unittest.main()
