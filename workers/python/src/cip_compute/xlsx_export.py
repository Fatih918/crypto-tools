"""Bounded-memory XLSX report generation for immutable backtest results.

The caller supplies already-persisted metadata and bounded row iterables. This
module never connects to a database, resolves candles, or reruns a strategy.
"""
from __future__ import annotations

from collections.abc import Iterable, Mapping
from datetime import datetime, timezone
from decimal import Decimal, InvalidOperation
from pathlib import Path
from typing import Any
from zipfile import BadZipFile, ZipFile

from openpyxl import Workbook, load_workbook
from openpyxl.cell import WriteOnlyCell
from openpyxl.styles import Font, PatternFill
from openpyxl.utils import get_column_letter

EXPORT_SCHEMA_VERSION = 1
REQUIRED_SHEETS = (
    "Summary", "Metrics", "Trades", "Equity Curve",
    "Monthly Returns", "Configuration", "Data Provenance",
)
MAX_EXCEL_SIGNIFICANT_DIGITS = 15
TRADE_COLUMNS = (
    "trade_id", "instrument_id", "timeframe", "side", "quantity",
    "entry_at", "exit_at", "entry_price", "exit_price",
    "executed_entry_price", "executed_exit_price",
    "entry_fee", "exit_fee", "entry_spread_cost", "exit_spread_cost",
    "entry_slippage_cost", "exit_slippage_cost", "total_trading_cost",
    "total_carry_cost", "initial_risk_amount", "gross_pnl", "net_pnl", "exit_reason",
)
EQUITY_COLUMNS = ("at", "cash", "equity", "open_positions")
MONTHLY_COLUMNS = ("month_utc", "start_equity", "end_equity", "return_percent", "equity_points")


class ExportValidationError(ValueError):
    """The report input violates the versioned XLSX export contract."""


def _mapping(value: Any, field: str) -> Mapping[str, Any]:
    if not isinstance(value, Mapping):
        raise ExportValidationError(f"{field} must be an object")
    return value


def _timestamp(value: Any, field: str) -> datetime:
    if isinstance(value, datetime):
        parsed = value
    elif isinstance(value, str):
        try:
            parsed = datetime.fromisoformat(value.replace("Z", "+00:00"))
        except ValueError as exc:
            raise ExportValidationError(f"{field} must be an RFC 3339 timestamp") from exc
    else:
        raise ExportValidationError(f"{field} must be an RFC 3339 timestamp")
    if parsed.tzinfo is None or parsed.utcoffset() is None:
        raise ExportValidationError(f"{field} must include a timezone")
    return parsed.astimezone(timezone.utc)


def _excel_datetime(value: Any, field: str) -> datetime:
    # Excel has no timezone-aware datetime type. Store UTC as a naive datetime
    # and label the column/header as UTC to make the conversion explicit.
    return _timestamp(value, field).replace(tzinfo=None)


def _decimal_cell(value: Any, field: str) -> Any:
    if value is None or value == "":
        return None
    try:
        number = Decimal(str(value))
    except (InvalidOperation, ValueError) as exc:
        raise ExportValidationError(f"{field} must be a decimal value") from exc
    if not number.is_finite():
        raise ExportValidationError(f"{field} must be finite")
    if len(number.as_tuple().digits) <= MAX_EXCEL_SIGNIFICANT_DIGITS:
        return float(number)
    # Excel preserves at most 15 significant digits. Keep the exact canonical
    # decimal text rather than silently corrupting high-precision accounting.
    return format(number, "f")


def _cell(ws: Any, value: Any, number_format: str | None = None) -> Any:
    cell = WriteOnlyCell(ws, value=value)
    if number_format:
        cell.number_format = number_format
    return cell


def _append_key_values(ws: Any, values: Mapping[str, Any]) -> None:
    ws.append(("Field", "Value"))
    for key in sorted(values):
        value = values[key]
        if isinstance(value, (dict, list, tuple)):
            import json
            value = json.dumps(value, sort_keys=True, separators=(",", ":"), ensure_ascii=False)
        ws.append((str(key), value))


def _validate_report(report: Mapping[str, Any]) -> tuple[Mapping[str, Any], ...]:
    metadata = _mapping(report.get("metadata"), "metadata")
    metrics = _mapping(report.get("metrics"), "metrics")
    configuration = _mapping(report.get("configuration"), "configuration")
    provenance = _mapping(report.get("provenance"), "provenance")
    required = ("run_id", "generated_at", "result_fingerprint", "result_schema_version", "export_schema_version", "initial_equity")
    for field in required:
        if metadata.get(field) in (None, ""):
            raise ExportValidationError(f"metadata.{field} is required")
    _timestamp(metadata["generated_at"], "metadata.generated_at")
    if metadata["export_schema_version"] != EXPORT_SCHEMA_VERSION:
        raise ExportValidationError("unsupported export schema version")
    fingerprint = metadata["result_fingerprint"]
    if not isinstance(fingerprint, str) or len(fingerprint) != 64 or any(c not in "0123456789abcdef" for c in fingerprint):
        raise ExportValidationError("metadata.result_fingerprint must be lowercase SHA-256")
    if not isinstance(report.get("trades"), Iterable) or isinstance(report.get("trades"), (str, bytes, Mapping)):
        raise ExportValidationError("trades must be an iterable of objects")
    if not isinstance(report.get("equity"), Iterable) or isinstance(report.get("equity"), (str, bytes, Mapping)):
        raise ExportValidationError("equity must be an iterable of objects")
    return metadata, metrics, configuration, provenance


def _close_unfinished_workbook(workbook: Workbook) -> None:
    """Close suspended write-only row generators before their XML streams."""
    for worksheet in workbook.worksheets:
        try:
            worksheet.close()
        except Exception:
            # Cleanup must not replace the validation/serialization exception.
            pass


def generate_xlsx(report: Mapping[str, Any], destination: str | Path, *, max_rows: int = 500_000) -> Path:
    """Write a valid XLSX workbook using write-only worksheets.

    max_rows counts data rows across trade and equity ledgers. Rows are
    rejected on overflow; no source data is silently truncated.
    """
    if max_rows < 1:
        raise ExportValidationError("max_rows must be positive")
    metadata, metrics, configuration, provenance = _validate_report(report)
    target = Path(destination)
    if target.suffix.lower() != ".xlsx":
        raise ExportValidationError("destination must use .xlsx extension")
    target.parent.mkdir(parents=True, exist_ok=True)

    workbook = Workbook(write_only=True)
    summary = workbook.create_sheet("Summary")
    metric_sheet = workbook.create_sheet("Metrics")
    trades_sheet = workbook.create_sheet("Trades")
    equity_sheet = workbook.create_sheet("Equity Curve")
    monthly_sheet = workbook.create_sheet("Monthly Returns")
    config_sheet = workbook.create_sheet("Configuration")
    provenance_sheet = workbook.create_sheet("Data Provenance")

    summary_values = {
        "run_id": metadata["run_id"],
        "generated_at_utc": _timestamp(metadata["generated_at"], "metadata.generated_at").isoformat(),
        "result_fingerprint": metadata["result_fingerprint"],
        "result_schema_version": metadata["result_schema_version"],
        "export_schema_version": metadata["export_schema_version"],
        "initial_equity": metadata["initial_equity"],
    }
    summary_values.update({f"metric.{key}": value for key, value in metrics.items()})
    _append_key_values(summary, summary_values)
    _append_key_values(metric_sheet, metrics)

    header_fill = PatternFill("solid", fgColor="1F2937")
    header_font = Font(color="FFFFFF", bold=True)
    for ws, headers in ((trades_sheet, TRADE_COLUMNS), (equity_sheet, EQUITY_COLUMNS), (monthly_sheet, MONTHLY_COLUMNS)):
        cells = []
        for header in headers:
            cell = _cell(ws, header)
            cell.fill = header_fill
            cell.font = header_font
            cells.append(cell)
        ws.append(cells)
        ws.freeze_panes = "A2"
        ws.auto_filter.ref = f"A1:{get_column_letter(len(headers))}1"

    row_count = 0
    for trade in report["trades"]:
        row = _mapping(trade, "trade")
        values = []
        for field in TRADE_COLUMNS:
            value = row.get(field)
            if field in ("entry_at", "exit_at") and value is not None:
                value = _cell(trades_sheet, _excel_datetime(value, f"trade.{field}"), "yyyy-mm-dd hh:mm:ss")
            elif field in {
                "quantity", "entry_price", "exit_price", "executed_entry_price", "executed_exit_price",
                "entry_fee", "exit_fee", "entry_spread_cost", "exit_spread_cost", "entry_slippage_cost",
                "exit_slippage_cost", "total_trading_cost", "total_carry_cost", "initial_risk_amount",
                "gross_pnl", "net_pnl",
            }:
                value = _decimal_cell(value, f"trade.{field}")
            values.append(value)
        trades_sheet.append(values)
        row_count += 1
        if row_count > max_rows:
            _close_unfinished_workbook(workbook)
            raise ExportValidationError("export row limit exceeded")

    monthly: dict[str, dict[str, Any]] = {}
    previous_equity = Decimal(str(metadata["initial_equity"]))
    if not previous_equity.is_finite() or previous_equity <= 0:
        raise ExportValidationError("metadata.initial_equity must be finite and positive")
    previous_at: datetime | None = None
    equity_count = 0
    for point in report["equity"]:
        row = _mapping(point, "equity point")
        at = _timestamp(row.get("at"), "equity.at")
        if previous_at is not None and at <= previous_at:
            raise ExportValidationError("equity observations must be strictly chronological")
        try:
            equity = Decimal(str(row.get("equity")))
        except (InvalidOperation, ValueError) as exc:
            raise ExportValidationError("equity values must be decimal strings") from exc
        if not equity.is_finite() or equity <= 0:
            raise ExportValidationError("equity values must be finite and positive")
        equity_sheet.append((
            _cell(equity_sheet, at.replace(tzinfo=None), "yyyy-mm-dd hh:mm:ss"),
            _decimal_cell(row.get("cash"), "equity.cash"),
            _decimal_cell(row.get("equity"), "equity.equity"),
            row.get("open_positions"),
        ))
        month = at.strftime("%Y-%m")
        if month not in monthly:
            monthly[month] = {"start": previous_equity, "end": equity, "count": 0}
        monthly[month]["end"] = equity
        monthly[month]["count"] += 1
        previous_equity = equity
        previous_at = at
        equity_count += 1
        row_count += 1
        if row_count > max_rows:
            _close_unfinished_workbook(workbook)
            raise ExportValidationError("export row limit exceeded")

    if equity_count == 0:
        raise ExportValidationError("at least one equity observation is required")
    for month in sorted(monthly):
        values = monthly[month]
        start = values["start"]
        end = values["end"]
        change = (end / start - Decimal(1)) * Decimal(100) if start else Decimal(0)
        monthly_sheet.append((month, _decimal_cell(start, "monthly.start_equity"),
                              _decimal_cell(end, "monthly.end_equity"),
                              _decimal_cell(change, "monthly.return_percent"), values["count"]))

    _append_key_values(config_sheet, configuration)
    _append_key_values(provenance_sheet, provenance)

    # Write to a private sibling temporary path; caller hands the completed
    # bytes to the storage adapter only after this function returns.
    temporary = target.with_name(f".{target.stem}.tmp.xlsx")
    try:
        workbook.save(temporary)
        _validate_ooxml(temporary)
        # Independent openpyxl reader verifies package readability and sheet set.
        check = load_workbook(temporary, read_only=True, data_only=False)
        try:
            if tuple(check.sheetnames) != REQUIRED_SHEETS:
                raise ExportValidationError("generated workbook sheet contract mismatch")
            # Write-only worksheets may omit the optional worksheet dimension
            # metadata, so read_only max_row can legitimately be None. Count
            # rows through the streaming reader instead of trusting dimensions.
            trade_rows = sum(1 for _ in check["Trades"].iter_rows(min_row=2, values_only=True))
            equity_rows = sum(1 for _ in check["Equity Curve"].iter_rows(min_row=2, values_only=True))
            if trade_rows + equity_rows > max_rows:
                raise ExportValidationError("generated workbook exceeds row limit")
        finally:
            check.close()
        temporary.replace(target)
    except Exception:
        # Write-only worksheets retain suspended XML row generators. Closing
        # each worksheet explicitly finalizes its generator and releases its
        # XML writer; attempting Workbook.save() on a rejected workbook can
        # instead leave generators referencing streams that are already closed.
        _close_unfinished_workbook(workbook)
        temporary.unlink(missing_ok=True)
        raise
    return target


def _validate_ooxml(path: Path) -> None:
    try:
        with ZipFile(path) as package:
            names = set(package.namelist())
            required = {"[Content_Types].xml", "xl/workbook.xml", "xl/worksheets/sheet1.xml"}
            if not required.issubset(names) or package.testzip() is not None:
                raise ExportValidationError("generated file is not a valid OOXML workbook")
    except (BadZipFile, OSError) as exc:
        raise ExportValidationError("generated file is not a valid OOXML ZIP package") from exc
