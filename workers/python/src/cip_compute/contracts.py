"""Versioned, JSON-compatible contracts shared with the Go control plane."""

from __future__ import annotations

import json
import re
from dataclasses import dataclass
from datetime import datetime, timezone
from typing import Any, Mapping
from uuid import UUID

JOB_SCHEMA_VERSION = "cip.job.v1"
RESULT_SCHEMA_VERSION = "cip.result.v1"
_JOB_TYPES = re.compile(r"^[a-z][a-z0-9_.-]{1,127}$")
_RESULT_STATUSES = frozenset({"succeeded", "failed", "cancelled"})


def _timestamp(value: str, field: str) -> datetime:
    if not isinstance(value, str) or not value.strip():
        raise ValueError(f"{field} must be an RFC 3339 timestamp")
    normalized = value[:-1] + "+00:00" if value.endswith("Z") else value
    try:
        parsed = datetime.fromisoformat(normalized)
    except ValueError as exc:
        raise ValueError(f"{field} must be an RFC 3339 timestamp") from exc
    if parsed.tzinfo is None or parsed.utcoffset() is None:
        raise ValueError(f"{field} must include a timezone")
    return parsed.astimezone(timezone.utc)


def _format_timestamp(value: datetime) -> str:
    if value.tzinfo is None or value.utcoffset() is None:
        raise ValueError("timestamps must include a timezone")
    return value.astimezone(timezone.utc).isoformat(timespec="microseconds").replace("+00:00", "Z")


def _uuid(value: str, field: str) -> str:
    try:
        return str(UUID(value))
    except (ValueError, TypeError, AttributeError) as exc:
        raise ValueError(f"{field} must be a UUID") from exc


def _json_object(value: Mapping[str, Any], field: str) -> dict[str, Any]:
    if not isinstance(value, Mapping):
        raise ValueError(f"{field} must be a JSON object")
    try:
        decoded = json.loads(json.dumps(dict(value), allow_nan=False, separators=(",", ":")))
    except (TypeError, ValueError) as exc:
        raise ValueError(f"{field} must contain only finite JSON values") from exc
    if not isinstance(decoded, dict):
        raise ValueError(f"{field} must be a JSON object")
    return decoded


@dataclass(frozen=True, slots=True)
class JobEnvelope:
    job_id: str
    job_type: str
    created_at: str
    correlation_id: str
    payload: Mapping[str, Any]

    def __post_init__(self) -> None:
        object.__setattr__(self, "job_id", _uuid(self.job_id, "job_id"))
        object.__setattr__(self, "correlation_id", _uuid(self.correlation_id, "correlation_id"))
        if not isinstance(self.job_type, str) or not _JOB_TYPES.fullmatch(self.job_type):
            raise ValueError("job_type must be a lowercase dotted identifier")
        object.__setattr__(self, "created_at", _format_timestamp(_timestamp(self.created_at, "created_at")))
        object.__setattr__(self, "payload", _json_object(self.payload, "payload"))

    def to_dict(self) -> dict[str, Any]:
        return {"schema_version": JOB_SCHEMA_VERSION, "job_id": self.job_id, "job_type": self.job_type,
                "created_at": self.created_at, "correlation_id": self.correlation_id, "payload": dict(self.payload)}

    @classmethod
    def from_dict(cls, value: Mapping[str, Any]) -> JobEnvelope:
        if not isinstance(value, Mapping):
            raise ValueError("job envelope must be a JSON object")
        version = value.get("schema_version")
        if version != JOB_SCHEMA_VERSION:
            raise ValueError(f"unsupported job schema_version: {version!r}")
        # Unknown fields are ignored for forward-compatible optional metadata.
        return cls(value.get("job_id"), value.get("job_type"), value.get("created_at"),
                   value.get("correlation_id"), value.get("payload"))


@dataclass(frozen=True, slots=True)
class ResultError:
    code: str
    message: str
    retryable: bool = False

    def __post_init__(self) -> None:
        if not isinstance(self.code, str) or not self.code.strip():
            raise ValueError("error code is required")
        if not isinstance(self.message, str) or not self.message.strip():
            raise ValueError("error message is required")
        if not isinstance(self.retryable, bool):
            raise ValueError("error retryable must be a boolean")

    def to_dict(self) -> dict[str, Any]:
        return {"code": self.code, "message": self.message, "retryable": self.retryable}


@dataclass(frozen=True, slots=True)
class JobResult:
    job_id: str
    status: str
    started_at: str
    completed_at: str
    worker_version: str
    output: Mapping[str, Any] | None = None
    error: ResultError | None = None

    def __post_init__(self) -> None:
        object.__setattr__(self, "job_id", _uuid(self.job_id, "job_id"))
        if self.status not in _RESULT_STATUSES:
            raise ValueError("status must be succeeded, failed, or cancelled")
        started = _timestamp(self.started_at, "started_at")
        completed = _timestamp(self.completed_at, "completed_at")
        if completed < started:
            raise ValueError("completed_at must not precede started_at")
        object.__setattr__(self, "started_at", _format_timestamp(started))
        object.__setattr__(self, "completed_at", _format_timestamp(completed))
        if not isinstance(self.worker_version, str) or not self.worker_version.strip():
            raise ValueError("worker_version is required")
        if self.output is not None:
            object.__setattr__(self, "output", _json_object(self.output, "output"))
        if self.status == "succeeded" and self.error is not None:
            raise ValueError("successful results must not contain an error")
        if self.status == "failed" and self.error is None:
            raise ValueError("failed results must contain an error")
        if self.error is not None and not isinstance(self.error, ResultError):
            raise ValueError("error must be a ResultError")

    def to_dict(self) -> dict[str, Any]:
        result = {"schema_version": RESULT_SCHEMA_VERSION, "job_id": self.job_id, "status": self.status,
                  "started_at": self.started_at, "completed_at": self.completed_at,
                  "worker_version": self.worker_version}
        if self.output is not None:
            result["output"] = dict(self.output)
        if self.error is not None:
            result["error"] = self.error.to_dict()
        return result

    @classmethod
    def from_dict(cls, value: Mapping[str, Any]) -> JobResult:
        if not isinstance(value, Mapping):
            raise ValueError("job result must be a JSON object")
        version = value.get("schema_version")
        if version != RESULT_SCHEMA_VERSION:
            raise ValueError(f"unsupported result schema_version: {version!r}")
        error_value = value.get("error")
        error = None
        if error_value is not None:
            if not isinstance(error_value, Mapping):
                raise ValueError("error must be a JSON object")
            error = ResultError(error_value.get("code"), error_value.get("message"), error_value.get("retryable", False))
        return cls(value.get("job_id"), value.get("status"), value.get("started_at"),
                   value.get("completed_at"), value.get("worker_version"), value.get("output"), error)
