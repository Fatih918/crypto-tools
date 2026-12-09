-- Persist immutable backtest outputs separately from the run manifest.
CREATE TABLE cip.backtest_run_results (
    run_id TEXT PRIMARY KEY REFERENCES cip.backtest_runs(run_id) ON DELETE RESTRICT,
    result_schema_version INTEGER NOT NULL CHECK (result_schema_version > 0),
    result_fingerprint CHAR(64) NOT NULL CHECK (result_fingerprint ~ '^[0-9a-f]{64}$'),
    trading_cost_policy JSONB NOT NULL CHECK (jsonb_typeof(trading_cost_policy) = 'object'),
    carry_cost_policy JSONB NOT NULL CHECK (jsonb_typeof(carry_cost_policy) = 'object'),
    stored_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE cip.backtest_trade_records (
    run_id TEXT NOT NULL,
    trade_id TEXT NOT NULL CHECK (length(btrim(trade_id)) > 0),
    instrument_id TEXT NOT NULL,
    timeframe TEXT NOT NULL,
    side TEXT NOT NULL CHECK (side IN ('long', 'short')),
    entry_at TIMESTAMPTZ NOT NULL,
    exit_at TIMESTAMPTZ NOT NULL CHECK (exit_at > entry_at),
    gross_pnl TEXT NOT NULL,
    net_pnl TEXT NOT NULL,
    payload JSONB NOT NULL CHECK (jsonb_typeof(payload) = 'object'),
    PRIMARY KEY (run_id, trade_id),
    FOREIGN KEY (run_id) REFERENCES cip.backtest_run_results(run_id) ON DELETE RESTRICT
);
CREATE INDEX backtest_trade_records_run_exit ON cip.backtest_trade_records(run_id, exit_at);

CREATE TABLE cip.backtest_equity_points (
    run_id TEXT NOT NULL REFERENCES cip.backtest_run_results(run_id) ON DELETE RESTRICT,
    point_index BIGINT NOT NULL CHECK (point_index >= 0),
    observed_at TIMESTAMPTZ NOT NULL,
    cash TEXT NOT NULL,
    equity TEXT NOT NULL,
    open_positions INTEGER NOT NULL CHECK (open_positions >= 0),
    PRIMARY KEY (run_id, point_index),
    UNIQUE (run_id, observed_at)
);

CREATE TABLE cip.backtest_carry_records (
    run_id TEXT NOT NULL,
    record_id TEXT NOT NULL CHECK (length(btrim(record_id)) > 0),
    trade_id TEXT NOT NULL,
    kind TEXT NOT NULL CHECK (kind IN ('funding', 'borrow')),
    instrument_id TEXT NOT NULL,
    occurred_at TIMESTAMPTZ NOT NULL,
    source_id TEXT NOT NULL,
    cost TEXT NOT NULL,
    payload JSONB NOT NULL CHECK (jsonb_typeof(payload) = 'object'),
    PRIMARY KEY (run_id, record_id),
    FOREIGN KEY (run_id, trade_id) REFERENCES cip.backtest_trade_records(run_id, trade_id) ON DELETE RESTRICT
);
CREATE INDEX backtest_carry_records_trade_time ON cip.backtest_carry_records(run_id, trade_id, occurred_at);

CREATE TABLE cip.backtest_order_rejections (
    run_id TEXT NOT NULL REFERENCES cip.backtest_run_results(run_id) ON DELETE RESTRICT,
    rejection_index BIGINT NOT NULL CHECK (rejection_index >= 0),
    candidate_id TEXT NOT NULL,
    occurred_at TIMESTAMPTZ NOT NULL,
    reason TEXT NOT NULL,
    PRIMARY KEY (run_id, rejection_index)
);

CREATE TABLE cip.backtest_performance_metrics (
    run_id TEXT PRIMARY KEY REFERENCES cip.backtest_run_results(run_id) ON DELETE RESTRICT,
    policy_id TEXT NOT NULL,
    policy_version INTEGER NOT NULL CHECK (policy_version > 0),
    payload JSONB NOT NULL CHECK (jsonb_typeof(payload) = 'object')
);

CREATE FUNCTION cip.reject_backtest_result_mutation()
RETURNS TRIGGER
LANGUAGE plpgsql
AS $$
BEGIN
    RAISE EXCEPTION 'backtest result records are immutable';
END;
$$;

CREATE TRIGGER backtest_run_results_append_only
BEFORE UPDATE OR DELETE ON cip.backtest_run_results
FOR EACH ROW EXECUTE FUNCTION cip.reject_backtest_result_mutation();
CREATE TRIGGER backtest_trade_records_append_only
BEFORE UPDATE OR DELETE ON cip.backtest_trade_records
FOR EACH ROW EXECUTE FUNCTION cip.reject_backtest_result_mutation();
CREATE TRIGGER backtest_equity_points_append_only
BEFORE UPDATE OR DELETE ON cip.backtest_equity_points
FOR EACH ROW EXECUTE FUNCTION cip.reject_backtest_result_mutation();
CREATE TRIGGER backtest_carry_records_append_only
BEFORE UPDATE OR DELETE ON cip.backtest_carry_records
FOR EACH ROW EXECUTE FUNCTION cip.reject_backtest_result_mutation();
CREATE TRIGGER backtest_order_rejections_append_only
BEFORE UPDATE OR DELETE ON cip.backtest_order_rejections
FOR EACH ROW EXECUTE FUNCTION cip.reject_backtest_result_mutation();
CREATE TRIGGER backtest_performance_metrics_append_only
BEFORE UPDATE OR DELETE ON cip.backtest_performance_metrics
FOR EACH ROW EXECUTE FUNCTION cip.reject_backtest_result_mutation();
