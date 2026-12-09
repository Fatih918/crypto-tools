DROP INDEX IF EXISTS cip.backtest_equity_points_run_time;
ALTER TABLE cip.backtest_equity_points
    ADD CONSTRAINT backtest_equity_points_run_id_observed_at_key UNIQUE (run_id, observed_at);
