-- Persist immutable backtest run manifests and append-only lifecycle events.
CREATE TABLE cip.backtest_runs (
    run_id TEXT PRIMARY KEY CHECK (length(btrim(run_id)) > 0),
    manifest_schema_version INTEGER NOT NULL CHECK (manifest_schema_version > 0),
    input_fingerprint CHAR(64) NOT NULL
        CHECK (input_fingerprint ~ '^[0-9a-f]{64}$'),
    manifest JSONB NOT NULL CHECK (jsonb_typeof(manifest) = 'object'),
    created_at TIMESTAMPTZ NOT NULL,
    stored_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX backtest_runs_fingerprint
    ON cip.backtest_runs (input_fingerprint, created_at DESC);

CREATE TABLE cip.backtest_run_events (
    event_id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    run_id TEXT NOT NULL REFERENCES cip.backtest_runs(run_id) ON DELETE RESTRICT,
    status TEXT NOT NULL CHECK (status IN ('queued', 'running', 'succeeded', 'failed', 'cancelled')),
    occurred_at TIMESTAMPTZ NOT NULL,
    UNIQUE (run_id, status)
);

CREATE INDEX backtest_run_events_history
    ON cip.backtest_run_events (run_id, event_id);

CREATE FUNCTION cip.reject_backtest_run_mutation()
RETURNS TRIGGER
LANGUAGE plpgsql
AS $$
BEGIN
    RAISE EXCEPTION 'backtest run manifests are immutable';
END;
$$;

CREATE TRIGGER backtest_runs_append_only
BEFORE UPDATE OR DELETE ON cip.backtest_runs
FOR EACH ROW EXECUTE FUNCTION cip.reject_backtest_run_mutation();

CREATE FUNCTION cip.reject_backtest_run_event_mutation()
RETURNS TRIGGER
LANGUAGE plpgsql
AS $$
BEGIN
    RAISE EXCEPTION 'backtest run lifecycle events are append-only';
END;
$$;

CREATE TRIGGER backtest_run_events_append_only
BEFORE UPDATE OR DELETE ON cip.backtest_run_events
FOR EACH ROW EXECUTE FUNCTION cip.reject_backtest_run_event_mutation();
