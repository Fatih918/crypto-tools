CREATE TABLE cip.experiment_partition_execution_events (
    event_id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    partition_execution_id TEXT NOT NULL
        REFERENCES cip.experiment_partition_executions(partition_execution_id) ON DELETE RESTRICT,
    attempt_number INTEGER NOT NULL CHECK (attempt_number >= 0),
    event_type TEXT NOT NULL CHECK (event_type IN ('queued', 'running', 'succeeded', 'failed', 'cancelled')),
    occurred_at TIMESTAMPTZ NOT NULL,
    error_code TEXT,
    backtest_run_id TEXT REFERENCES cip.backtest_runs(run_id) ON DELETE RESTRICT,
    result_fingerprint CHAR(64)
        CHECK (result_fingerprint IS NULL OR result_fingerprint ~ '^[0-9a-f]{64}$'),
    CHECK ((event_type = 'failed' AND error_code IS NOT NULL) OR (event_type <> 'failed' AND error_code IS NULL)),
    CHECK ((event_type = 'succeeded' AND result_fingerprint IS NOT NULL) OR (event_type <> 'succeeded' AND result_fingerprint IS NULL)),
    CHECK ((event_type IN ('running', 'succeeded', 'failed', 'cancelled') AND backtest_run_id IS NOT NULL)
        OR (event_type = 'queued' AND backtest_run_id IS NULL)),
    CHECK ((event_type = 'queued' AND attempt_number = 0) OR (event_type = 'running' AND attempt_number > 0)
        OR (event_type IN ('succeeded', 'failed', 'cancelled') AND attempt_number > 0))
);

-- Existing partition identities may have been persisted before this ledger
-- existed. Seed their canonical initial state without rewriting the identities.
INSERT INTO cip.experiment_partition_execution_events
    (partition_execution_id, attempt_number, event_type, occurred_at)
SELECT partition_execution_id, 0, 'queued', created_at
FROM cip.experiment_partition_executions;

CREATE INDEX experiment_partition_execution_events_order
    ON cip.experiment_partition_execution_events(partition_execution_id, event_id);
CREATE INDEX experiment_partition_execution_events_run
    ON cip.experiment_partition_execution_events(backtest_run_id)
    WHERE backtest_run_id IS NOT NULL;

CREATE TRIGGER experiment_partition_execution_events_append_only
BEFORE UPDATE OR DELETE ON cip.experiment_partition_execution_events
FOR EACH ROW EXECUTE FUNCTION cip.reject_experiment_record_mutation();
