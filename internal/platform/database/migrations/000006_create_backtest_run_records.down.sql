DROP TRIGGER IF EXISTS backtest_run_events_append_only ON cip.backtest_run_events;
DROP TRIGGER IF EXISTS backtest_runs_append_only ON cip.backtest_runs;
DROP FUNCTION IF EXISTS cip.reject_backtest_run_event_mutation();
DROP FUNCTION IF EXISTS cip.reject_backtest_run_mutation();
DROP TABLE IF EXISTS cip.backtest_run_events;
DROP TABLE IF EXISTS cip.backtest_runs;
