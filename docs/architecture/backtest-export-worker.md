# Bounded persisted-result reader for XLSX exports

The export worker must not call the full backtest result reconstruction API: that API materializes all trades, equity points, carry records and rejections in memory to verify the complete result fingerprint. XLSX generation has a separate bounded-read path.

The application export source reads the persisted result summary, validates aggregate trade/equity row counts against the configured total row ceiling, then streams each required ledger using the existing keyset-paginated result repository. It retains at most one page (maximum 100 rows), validates each row as JSON, preserves repository order, propagates cancellation and writer errors, and rejects pagination cursor stalls. It does not rerun a strategy or read market candles.

This increment is a data-source primitive only. It does not start or finalize queue jobs, spawn Python, publish artifacts, or expose download routes. The next increment will connect this bounded source to a dedicated streaming Python export process and the lease-guarded export lifecycle.
