-- Export metadata is mutable lifecycle state; its event ledger is append-only.
CREATE TABLE cip.backtest_exports (
    export_id UUID PRIMARY KEY,
    run_id TEXT NOT NULL REFERENCES cip.backtest_runs(run_id) ON DELETE RESTRICT,
    export_schema_version INTEGER NOT NULL CHECK (export_schema_version > 0),
    status TEXT NOT NULL CHECK (status IN ('queued', 'running', 'available', 'failed')),
    storage_key TEXT UNIQUE,
    artifact_sha256 CHAR(64) CHECK (artifact_sha256 IS NULL OR artifact_sha256 ~ '^[0-9a-f]{64}$'),
    artifact_bytes BIGINT CHECK (artifact_bytes IS NULL OR artifact_bytes > 0),
    attempt_count INTEGER NOT NULL DEFAULT 0 CHECK (attempt_count >= 0),
    failure_code TEXT,
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL,
    available_at TIMESTAMPTZ,
    UNIQUE (run_id, export_schema_version),
    CHECK (updated_at >= created_at),
    CHECK (
        (status = 'available'
            AND storage_key IS NOT NULL
            AND artifact_sha256 IS NOT NULL
            AND artifact_bytes IS NOT NULL
            AND available_at IS NOT NULL
            AND failure_code IS NULL)
        OR
        (status <> 'available'
            AND artifact_sha256 IS NULL
            AND artifact_bytes IS NULL
            AND available_at IS NULL)
    ),
    CHECK ((status = 'failed' AND failure_code IS NOT NULL) OR (status <> 'failed' AND failure_code IS NULL))
);

CREATE INDEX backtest_exports_status_created ON cip.backtest_exports(status, created_at, export_id);
CREATE INDEX backtest_exports_run_created ON cip.backtest_exports(run_id, created_at DESC);

CREATE TABLE cip.backtest_export_events (
    event_id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    export_id UUID NOT NULL REFERENCES cip.backtest_exports(export_id) ON DELETE RESTRICT,
    status TEXT NOT NULL CHECK (status IN ('queued', 'running', 'available', 'failed')),
    occurred_at TIMESTAMPTZ NOT NULL,
    failure_code TEXT,
    artifact_sha256 CHAR(64) CHECK (artifact_sha256 IS NULL OR artifact_sha256 ~ '^[0-9a-f]{64}$'),
    CHECK ((status = 'failed' AND failure_code IS NOT NULL) OR (status <> 'failed' AND failure_code IS NULL)),
    CHECK ((status = 'available' AND artifact_sha256 IS NOT NULL) OR (status <> 'available' AND artifact_sha256 IS NULL))
);

CREATE INDEX backtest_export_events_export_order ON cip.backtest_export_events(export_id, event_id);

CREATE FUNCTION cip.reject_backtest_export_event_mutation()
RETURNS TRIGGER
LANGUAGE plpgsql
AS $$
BEGIN
    RAISE EXCEPTION 'backtest export events are append-only';
END;
$$;

CREATE TRIGGER backtest_export_events_append_only
BEFORE UPDATE OR DELETE ON cip.backtest_export_events
FOR EACH ROW EXECUTE FUNCTION cip.reject_backtest_export_event_mutation();
