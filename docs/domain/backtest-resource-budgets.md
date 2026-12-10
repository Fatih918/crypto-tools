# Backtest resource budgets

## Purpose

The backtest execution path must remain usable on local-first machines with constrained memory and CPU. This document defines deterministic admission bounds; it does not claim a fixed RAM requirement or guarantee performance on every device.

## Dataset candle budget

The dataset budget is global across all instrument/timeframe scopes in one run:

- Default local-worker budget: 50,000 candles.
- Absolute implementation ceiling: 500,000 candles.
- Worker override: `CIP_BACKTEST_MAX_DATASET_CANDLES`, integer from 1 through 500,000.
- Invalid, zero, negative, non-integer, or over-ceiling values fail worker startup.
- The PostgreSQL resolver applies the limit while reading rows and requests at most one observation beyond the remaining budget to detect overflow.
- The canonical dataset builder enforces the same configured limit before creating canonical and portfolio representations.
- `BuildDatasetSnapshot` uses the 50,000 default. Callers that deliberately need a different budget must use `BuildDatasetSnapshotWithLimit`.

The 500,000 value is a hard safety ceiling, not a recommended low-device setting. Raising the worker override does not make the workload memory-safe; operators must validate the workload against their machine first.

## Worker concurrency

The current supervisor claims and executes one job at a time per worker process. This is an intentional conservative default and avoids unbounded in-process backtest concurrency.

Running multiple worker processes multiplies the possible concurrent workload. On low-memory machines, run one worker process. There is not yet a cross-process global CPU/RAM scheduler or automatic host-memory detection.

## Database connections

The worker reuses the shared PostgreSQL pool configuration. Configure `CIP_DATABASE_MAX_CONNS` and `CIP_DATABASE_MIN_CONNS` to fit the local database and application footprint. Connection limits bound database sessions; they are not a direct RAM budget.

## Failure semantics

A dataset above the configured candle budget fails explicitly with `ErrDatasetTooLarge`. The worker must not truncate, sample, or silently narrow the dataset because that would change the immutable dataset identity and backtest result.

A budget rejection is a deterministic input/configuration failure, not a transient retry condition. The run should be failed with a clear permanent error once the managed handler classification is wired for this error.

## What this does not guarantee

- Candle count is not an exact memory estimator; candle string lengths, source hashes, number of scopes, Go allocator behavior, and intermediate canonical representations affect peak memory.
- No automatic CPU throttling or host RAM detection is implemented.
- No global concurrency control exists across multiple worker processes.
- No hardware-specific 4 GB or 8 GB performance claim is made yet.

## Validation still required

Before publishing minimum hardware requirements, add reproducible benchmarks and run them on representative 4 GB and 8 GB machines. Measure peak resident memory, wall time, CPU utilization, PostgreSQL memory, and API responsiveness for representative one-scope and multi-scope datasets. Keep the result and machine details with the release acceptance evidence.
