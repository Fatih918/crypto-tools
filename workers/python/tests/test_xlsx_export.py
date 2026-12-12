from __future__ import annotations

import gc
import sys
import tempfile
import unittest
from pathlib import Path
from zipfile import ZipFile

from openpyxl import load_workbook

from cip_compute.xlsx_export import (
    EXPORT_SCHEMA_VERSION,
    REQUIRED_SHEETS,
    ExportValidationError,
    generate_xlsx,
)

RUN_ID = "8f9f0a11-1b22-4c33-8d44-556677889900"
FINGERPRINT = "a" * 64


def report() -> dict:
    return {
        "metadata": {
            "run_id": RUN_ID,
            "generated_at": "2026-12-12T10:00:00Z",
            "result_fingerprint": FINGERPRINT,
            "result_schema_version": 1,
            "export_schema_version": EXPORT_SCHEMA_VERSION,
            "initial_equity": "1000",
        },
        "metrics": {
            "trade_count": 1,
            "win_rate_percent": "100",
            "profit_factor_status": "undefined",
            "net_profit": "12.345678901234567890",
        },
        "configuration": {"strategy_id": "fixture.strategy", "strategy_version": 1},
        "provenance": {"dataset_fingerprint": FINGERPRINT, "provider_id": "fixture"},
        "trades": [{
            "trade_id": "trade-1", "instrument_id": "BTCUSDT", "timeframe": "1h",
            "side": "long", "quantity": "0.125", "entry_at": "2026-12-01T00:00:00Z",
            "exit_at": "2026-12-01T01:00:00Z", "entry_price": "80000",
            "exit_price": "80100", "executed_entry_price": "80001",
            "executed_exit_price": "80099", "entry_fee": "1", "exit_fee": "1",
            "entry_spread_cost": "0.1", "exit_spread_cost": "0.1",
            "entry_slippage_cost": "0.2", "exit_slippage_cost": "0.2",
            "total_trading_cost": "2.6", "total_carry_cost": "0",
            "initial_risk_amount": "100", "gross_pnl": "12.5",
            "net_pnl": "9.9", "exit_reason": "take_profit",
        }],
        "equity": [
            {"at": "2026-11-30T23:00:00Z", "cash": "1000", "equity": "1000", "open_positions": 0},
            {"at": "2026-12-01T00:00:00Z", "cash": "1009.9", "equity": "1009.9", "open_positions": 0},
            {"at": "2026-12-31T23:00:00Z", "cash": "1020", "equity": "1020", "open_positions": 0},
        ],
    }


class XLSXExportTests(unittest.TestCase):
    def test_generates_valid_workbook_with_required_sheets_and_rows(self) -> None:
        with tempfile.TemporaryDirectory() as directory:
            destination = Path(directory) / "report.xlsx"
            generated = generate_xlsx(report(), destination)
            self.assertEqual(generated, destination)
            with ZipFile(destination) as package:
                self.assertIsNone(package.testzip())
                self.assertIn("xl/workbook.xml", package.namelist())
            workbook = load_workbook(destination, read_only=True, data_only=True)
            try:
                self.assertEqual(tuple(workbook.sheetnames), REQUIRED_SHEETS)
                trade_rows = list(workbook["Trades"].iter_rows(values_only=True))
                equity_rows = list(workbook["Equity Curve"].iter_rows(values_only=True))
                self.assertEqual(len(trade_rows), 2)
                self.assertEqual(len(equity_rows), 4)
                summary_rows = list(workbook["Summary"].iter_rows(values_only=True))
                self.assertIn(("run_id", RUN_ID), summary_rows)
                # >15 significant digits are kept as exact text, not rounded.
                metrics = list(workbook["Metrics"].iter_rows(values_only=True))
                self.assertIn(("net_profit", "12.345678901234567890"), metrics)
                monthly = list(workbook["Monthly Returns"].iter_rows(values_only=True))
                self.assertEqual(monthly[1][0], "2026-11")
                self.assertEqual(monthly[2][0], "2026-12")
                self.assertAlmostEqual(monthly[2][3], 2.0, places=8)
            finally:
                workbook.close()

    def test_rejects_row_limit_without_publishing_destination_or_leaking_generators(self) -> None:
        data = report()
        unraisable: list[object] = []
        previous_hook = sys.unraisablehook
        sys.unraisablehook = lambda error: unraisable.append(error)
        try:
            with tempfile.TemporaryDirectory() as directory:
                destination = Path(directory) / "report.xlsx"
                with self.assertRaises(ExportValidationError):
                    generate_xlsx(data, destination, max_rows=2)
                self.assertFalse(destination.exists())
                self.assertFalse((Path(directory) / ".report.tmp.xlsx").exists())
            gc.collect()
        finally:
            sys.unraisablehook = previous_hook
        self.assertEqual(unraisable, [])

    def test_rejects_missing_metadata_and_invalid_fingerprint(self) -> None:
        for mutate in (
            lambda value: value["metadata"].pop("result_fingerprint"),
            lambda value: value["metadata"].update(result_fingerprint="not-a-digest"),
        ):
            data = report()
            mutate(data)
            with tempfile.TemporaryDirectory() as directory:
                with self.assertRaises(ExportValidationError):
                    generate_xlsx(data, Path(directory) / "report.xlsx")

    def test_rejects_non_chronological_equity(self) -> None:
        data = report()
        data["equity"][2], data["equity"][1] = data["equity"][1], data["equity"][2]
        with tempfile.TemporaryDirectory() as directory:
            with self.assertRaises(ExportValidationError):
                generate_xlsx(data, Path(directory) / "report.xlsx")


if __name__ == "__main__":
    unittest.main()
