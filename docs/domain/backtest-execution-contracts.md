# M13.3.1 execution contracts

## Purpose

Define deterministic, transport- and storage-independent contracts for simulated orders, fills, position sizing, portfolio configuration, open positions, and completed trades. This increment does not execute orders or persist portfolios.

## Numeric representation

Execution and accounting values are canonical decimal strings, not binary floating-point values. This avoids silently introducing binary rounding into quantities, prices, balances, and gross P&L. Values must use a non-negative base-10 form without exponent notation; gross P&L may be signed.

## Order and fill timing

- Orders carry both submission and earliest-eligibility timestamps in UTC.
- Eligibility cannot precede submission.
- The baseline execution model is `ohlcv-next-open-v1`: a market order is eligible at the next candle open.
- A fill timestamp must equal the candle open timestamp used by the model.
- Every fill retains the dataset SHA-256 fingerprint and execution-model identity/version.

## OHLCV ambiguity and partial fills

The baseline policy is deliberately conservative and reproducible:

- Partial fills are **not simulated** in v1. Orders are all-or-none; an order either fills in full at the eligible open or is rejected by the simulator. It must never be silently reduced.
- If stop and target are both touched inside one OHLC candle and their order cannot be observed, stop-first wins.
- Opening gaps are processed before intrabar high/low, consistent with M13.2's event ordering.
- This model does not claim queue position, intrabar liquidity, or exchange-realistic fills. Volume participation and more detailed fill models require a separately versioned policy and data support.

## Sizing and portfolio constraints

- Position sizing uses a fixed fraction of current portfolio equity as the risk budget, bounded by a maximum notional fraction.
- Quantity is rounded down to the instrument quantity step; quantities below minimum are rejected, never rounded up.
- Portfolio configuration declares quote currency, initial cash, short permission, and maximum concurrent positions.
- Cash and open-position constraints are checked before accepting an entry. Shorts require explicit permission.
- This increment defines contracts only; the next M13.3 implementation increment will implement deterministic sizing, order processing, portfolio transitions, and ledger generation.

## Trade ledger

A completed trade records run/instrument identity, side, quantity, entry/exit prices and UTC timestamps, exit reason, and gross P&L. Fees, spread, slippage, funding, and borrow costs are intentionally excluded until M13.4; gross and net P&L must not be conflated.

## Non-goals

No live exchange access, broker connectivity, partial execution model, fee/cost calculation, persistence, HTTP endpoint, or worker integration is introduced.
