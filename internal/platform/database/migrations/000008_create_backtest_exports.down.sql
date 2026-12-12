DROP TRIGGER IF EXISTS backtest_export_events_append_only ON cip.backtest_export_events;
DROP FUNCTION IF EXISTS cip.reject_backtest_export_event_mutation();
DROP TABLE IF EXISTS cip.backtest_export_events;
DROP TABLE IF EXISTS cip.backtest_exports;
