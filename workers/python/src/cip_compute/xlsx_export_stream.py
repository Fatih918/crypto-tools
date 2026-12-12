"""Dedicated bounded NDJSON-to-XLSX process for persisted backtest exports.

The process spools trade/equity rows to private temporary JSONL files, then
feeds file-backed iterators to the write-only workbook generator. It never
accepts a database connection, market candles, or strategy execution input.
"""
from __future__ import annotations

import argparse
import json
import sys
import tempfile
from collections.abc import Iterator, TextIO
from pathlib import Path
from typing import Any

from .xlsx_export import EXPORT_SCHEMA_VERSION, ExportValidationError, generate_xlsx

DEFAULT_MAX_LINE_BYTES = 1024 * 1024
DEFAULT_MAX_ROWS = 500_000
DEFAULT_MAX_INPUT_BYTES = 512 * 1024 * 1024
_HEADER_TYPES = ("metadata", "metrics", "configuration", "provenance")


def _reject_constant(value: str) -> None:
    raise ValueError(f"non-finite JSON number is not allowed: {value}")


def _read_object(source: TextIO, max_line_bytes: int) -> tuple[dict[str, Any], int] | None:
    line = source.readline(max_line_bytes + 1)
    if line == "":
        return None
    if len(line.encode("utf-8")) > max_line_bytes:
        raise ExportValidationError("input record exceeds configured line limit")
    if not line.endswith("\n"):
        raise ExportValidationError("every input record must end with newline")
    try:
        value = json.loads(line, parse_constant=_reject_constant)
    except (json.JSONDecodeError, ValueError) as exc:
        raise ExportValidationError("input contains invalid JSON") from exc
    if not isinstance(value, dict):
        raise ExportValidationError("input record must be a JSON object")
    return value, len(line.encode("utf-8"))


def _file_rows(path: Path) -> Iterator[dict[str, Any]]:
    with path.open("r", encoding="utf-8") as source:
        for line in source:
            value = json.loads(line, parse_constant=_reject_constant)
            if not isinstance(value, dict):
                raise ExportValidationError("spooled ledger row must be an object")
            yield value


def consume_stream(
    source: TextIO,
    destination: Path,
    *,
    max_rows: int = DEFAULT_MAX_ROWS,
    max_line_bytes: int = DEFAULT_MAX_LINE_BYTES,
    max_input_bytes: int = DEFAULT_MAX_INPUT_BYTES,
) -> Path:
    """Consume the versioned stream and atomically generate the XLSX output."""
    if max_rows < 1 or max_line_bytes < 1 or max_input_bytes < 1:
        raise ExportValidationError("row, line and total input limits must be positive")

    header: dict[str, dict[str, Any]] = {}
    expected_index = 0
    ledger_phase = 0  # 0 = trades, 1 = equity
    total_rows = 0
    total_input_bytes = 0
    ended = False

    with tempfile.TemporaryDirectory(prefix="cip-xlsx-stream-") as temporary:
        trade_path = Path(temporary) / "trades.jsonl"
        equity_path = Path(temporary) / "equity.jsonl"
        with trade_path.open("w", encoding="utf-8") as trades, equity_path.open("w", encoding="utf-8") as equity:
            while True:
                item = _read_object(source, max_line_bytes)
                if item is None:
                    break
                record, record_bytes = item
                total_input_bytes += record_bytes
                if total_input_bytes > max_input_bytes:
                    raise ExportValidationError("total input byte limit exceeded")
                kind = record.get("type")
                if ended:
                    raise ExportValidationError("records after end marker are not allowed")
                if expected_index < len(_HEADER_TYPES):
                    expected = _HEADER_TYPES[expected_index]
                    if kind != expected or set(record) != {"type", "value"} or not isinstance(record["value"], dict):
                        raise ExportValidationError(f"expected {expected} header record")
                    header[expected] = record["value"]
                    expected_index += 1
                    continue
                if kind == "end":
                    if set(record) != {"type"}:
                        raise ExportValidationError("end record must not contain extra fields")
                    ended = True
                    continue
                if kind != "row" or set(record) != {"type", "ledger", "value"} or not isinstance(record["value"], dict):
                    raise ExportValidationError("expected ledger row or end record")
                ledger = record["ledger"]
                if ledger == "trades" and ledger_phase == 0:
                    target = trades
                elif ledger == "equity":
                    ledger_phase = 1
                    target = equity
                else:
                    raise ExportValidationError("ledger rows must be trades followed by equity")
                total_rows += 1
                if total_rows > max_rows:
                    raise ExportValidationError("export row limit exceeded")
                target.write(json.dumps(record["value"], separators=(",", ":"), allow_nan=False) + "\n")
            if expected_index != len(_HEADER_TYPES) or not ended:
                raise ExportValidationError("stream ended before all headers and end marker")
            if source.read(1) != "":
                raise ExportValidationError("trailing data after end marker")

        report = {
            "metadata": header["metadata"],
            "metrics": header["metrics"],
            "configuration": header["configuration"],
            "provenance": header["provenance"],
            "trades": _file_rows(trade_path),
            "equity": _file_rows(equity_path),
        }
        if report["metadata"].get("export_schema_version") != EXPORT_SCHEMA_VERSION:
            raise ExportValidationError("unsupported export schema version")
        return generate_xlsx(report, destination, max_rows=max_rows)


def main() -> int:
    parser = argparse.ArgumentParser(description="Generate a bounded XLSX report from persisted-result NDJSON.")
    parser.add_argument("--output", required=True, type=Path)
    parser.add_argument("--max-rows", type=int, default=DEFAULT_MAX_ROWS)
    parser.add_argument("--max-line-bytes", type=int, default=DEFAULT_MAX_LINE_BYTES)
    parser.add_argument("--max-input-bytes", type=int, default=DEFAULT_MAX_INPUT_BYTES)
    args = parser.parse_args()
    try:
        output = consume_stream(
            sys.stdin, args.output, max_rows=args.max_rows,
            max_line_bytes=args.max_line_bytes, max_input_bytes=args.max_input_bytes,
        )
    except (ExportValidationError, OSError) as exc:
        print(f"cip-xlsx-export: {exc}", file=sys.stderr)
        return 2
    print(json.dumps({"status": "succeeded", "artifact": output.name}, separators=(",", ":")))
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
