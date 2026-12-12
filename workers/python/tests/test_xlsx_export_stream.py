from __future__ import annotations

import io
import json
import tempfile
import unittest
from pathlib import Path

from openpyxl import load_workbook

from cip_compute.xlsx_export import EXPORT_SCHEMA_VERSION, REQUIRED_SHEETS
from cip_compute.xlsx_export_stream import consume_stream
from cip_compute.xlsx_export import ExportValidationError

RUN_ID = "8f9f0a11-1b22-4c33-8d44-556677889900"
FINGERPRINT = "a" * 64


def records() -> str:
    values = [
        {"type": "metadata", "value": {
            "run_id": RUN_ID, "generated_at": "2026-12-12T10:00:00Z",
            "result_fingerprint": FINGERPRINT, "result_schema_version": 1,
            "export_schema_version": EXPORT_SCHEMA_VERSION, "initial_equity": "1000",
        }},
        {"type": "metrics", "value": {"trade_count": 1, "net_profit": "2.5"}},
        {"type": "configuration", "value": {"strategy_id": "fixture", "strategy_version": 1}},
        {"type": "provenance", "value": {"dataset_fingerprint": FINGERPRINT}},
        {"type": "row", "ledger": "trades", "value": {
            "trade_id": "trade-1", "side": "long", "quantity": "0.1",
            "entry_at": "2026-12-01T00:00:00Z", "exit_at": "2026-12-01T01:00:00Z",
            "entry_price": "100", "exit_price": "102", "gross_pnl": "2.5", "net_pnl": "2.5",
        }},
        {"type": "row", "ledger": "equity", "value": {
            "at": "2026-12-01T00:00:00Z", "cash": "1000", "equity": "1000", "open_positions": 0,
        }},
        {"type": "row", "ledger": "equity", "value": {
            "at": "2026-12-01T01:00:00Z", "cash": "1002.5", "equity": "1002.5", "open_positions": 0,
        }},
        {"type": "end"},
    ]
    return "".join(json.dumps(value, separators=(",", ":")) + "\n" for value in values)


class XLSXStreamProcessTests(unittest.TestCase):
    def test_streams_rows_to_valid_workbook(self) -> None:
        with tempfile.TemporaryDirectory() as directory:
            target = Path(directory) / "streamed.xlsx"
            consume_stream(io.StringIO(records()), target)
            workbook = load_workbook(target, read_only=True, data_only=True)
            try:
                self.assertEqual(tuple(workbook.sheetnames), REQUIRED_SHEETS)
                self.assertEqual(sum(1 for _ in workbook["Trades"].iter_rows()), 2)
                self.assertEqual(sum(1 for _ in workbook["Equity Curve"].iter_rows()), 3)
            finally:
                workbook.close()

    def test_rejects_rows_after_equity_and_missing_end(self) -> None:
        malformed = records().replace(
            '{"type":"end"}\n',
            '{"type":"row","ledger":"trades","value":{}}\n{"type":"end"}\n',
        )
        with tempfile.TemporaryDirectory() as directory:
            with self.assertRaises(ExportValidationError):
                consume_stream(io.StringIO(malformed), Path(directory) / "bad.xlsx")
            self.assertFalse((Path(directory) / "bad.xlsx").exists())
        with tempfile.TemporaryDirectory() as directory:
            with self.assertRaises(ExportValidationError):
                consume_stream(io.StringIO(records().rsplit('{"type":"end"}\n', 1)[0]), Path(directory) / "bad.xlsx")

    def test_enforces_total_rows_and_line_bytes(self) -> None:
        with tempfile.TemporaryDirectory() as directory:
            with self.assertRaises(ExportValidationError):
                consume_stream(io.StringIO(records()), Path(directory) / "limited.xlsx", max_rows=2)
            self.assertFalse((Path(directory) / "limited.xlsx").exists())
        with tempfile.TemporaryDirectory() as directory:
            with self.assertRaises(ExportValidationError):
                consume_stream(io.StringIO(records()), Path(directory) / "small-line.xlsx", max_line_bytes=32)
        with tempfile.TemporaryDirectory() as directory:
            with self.assertRaises(ExportValidationError):
                consume_stream(io.StringIO(records()), Path(directory) / "small-total.xlsx", max_input_bytes=128)

    def test_rejects_trailing_data_and_invalid_json(self) -> None:
        with tempfile.TemporaryDirectory() as directory:
            with self.assertRaises(ExportValidationError):
                consume_stream(io.StringIO(records() + '{}\n'), Path(directory) / "trailing.xlsx")
            with self.assertRaises(ExportValidationError):
                consume_stream(io.StringIO('not-json\n'), Path(directory) / "invalid.xlsx")


if __name__ == "__main__":
    unittest.main()
