-- Portfolio equity snapshots can occur more than once at a timestamp when
-- multiple instrument events share the same open time. point_index is the
-- authoritative order; observed_at remains indexed for time-range queries.
ALTER TABLE cip.backtest_equity_points
    DROP CONSTRAINT IF EXISTS backtest_equity_points_run_id_observed_at_key;
CREATE INDEX backtest_equity_points_run_time
    ON cip.backtest_equity_points(run_id, observed_at, point_index);
