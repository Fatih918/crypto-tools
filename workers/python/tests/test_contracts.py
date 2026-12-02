from __future__ import annotations

import unittest

from cip_compute.contracts import JOB_SCHEMA_VERSION, RESULT_SCHEMA_VERSION, JobEnvelope, JobResult, ResultError

JOB_ID = "f8e5c6e4-9e36-4d8c-9e6d-8f5fbc7d1b10"
CORRELATION_ID = "4c0b8b3d-2f8a-4f1a-9c2b-5a6d8e7f9012"
STARTED = "2026-12-02T10:00:00Z"
COMPLETED = "2026-12-02T10:00:01+00:00"


class JobEnvelopeTests(unittest.TestCase):
    def test_round_trip_and_utc_normalization(self) -> None:
        job = JobEnvelope(JOB_ID, "marketdata.normalize", "2026-12-02T12:00:00+02:00", CORRELATION_ID,
                          {"instrument_id": "btc-usdt", "limit": 100})
        encoded = job.to_dict()
        self.assertEqual(encoded["schema_version"], JOB_SCHEMA_VERSION)
        self.assertEqual(encoded["created_at"], "2026-12-02T10:00:00.000000Z")
        self.assertEqual(JobEnvelope.from_dict(encoded), job)

    def test_unknown_fields_are_forward_compatible(self) -> None:
        encoded = {"schema_version": JOB_SCHEMA_VERSION, "job_id": JOB_ID, "job_type": "marketdata.normalize",
                   "created_at": STARTED, "correlation_id": CORRELATION_ID, "payload": {},
                   "future_metadata": {"trace": "abc"}}
        self.assertEqual(JobEnvelope.from_dict(encoded).job_id, JOB_ID)

    def test_rejects_unknown_schema_version(self) -> None:
        with self.assertRaisesRegex(ValueError, "unsupported job schema_version"):
            JobEnvelope.from_dict({"schema_version": "cip.job.v2"})

    def test_rejects_naive_timestamp(self) -> None:
        with self.assertRaisesRegex(ValueError, "timezone"):
            JobEnvelope(JOB_ID, "marketdata.normalize", "2026-12-02T10:00:00", CORRELATION_ID, {})

    def test_rejects_non_json_and_non_finite_payload(self) -> None:
        for invalid in (float("nan"), object()):
            with self.assertRaisesRegex(ValueError, "finite JSON"):
                JobEnvelope(JOB_ID, "marketdata.normalize", STARTED, CORRELATION_ID, {"value": invalid})


class JobResultTests(unittest.TestCase):
    def test_success_round_trip(self) -> None:
        result = JobResult(JOB_ID, "succeeded", STARTED, COMPLETED, "0.1.0", output={"rows": 42})
        encoded = result.to_dict()
        self.assertEqual(encoded["schema_version"], RESULT_SCHEMA_VERSION)
        self.assertEqual(JobResult.from_dict(encoded), result)

    def test_failed_result_requires_typed_error(self) -> None:
        with self.assertRaisesRegex(ValueError, "must contain an error"):
            JobResult(JOB_ID, "failed", STARTED, COMPLETED, "0.1.0")
        result = JobResult(JOB_ID, "failed", STARTED, COMPLETED, "0.1.0",
                           error=ResultError("DATA_INVALID", "Input data is invalid", retryable=False))
        self.assertEqual(result.to_dict()["error"]["code"], "DATA_INVALID")

    def test_rejects_completion_before_start(self) -> None:
        with self.assertRaisesRegex(ValueError, "must not precede"):
            JobResult(JOB_ID, "succeeded", COMPLETED, STARTED, "0.1.0")


if __name__ == "__main__":
    unittest.main()
