CREATE TABLE cip.experiment_walk_forward_window_test_evidence (
    execution_id TEXT PRIMARY KEY
        REFERENCES cip.experiment_walk_forward_window_test_executions(execution_id) ON DELETE RESTRICT,
    experiment_id UUID NOT NULL,
    schedule_fingerprint CHAR(64) NOT NULL CHECK (schedule_fingerprint ~ '^[0-9a-f]{64}$'),
    window_id CHAR(64) NOT NULL CHECK (window_id ~ '^[0-9a-f]{64}$'),
    selection_fingerprint CHAR(64) NOT NULL CHECK (selection_fingerprint ~ '^[0-9a-f]{64}$'),
    backtest_run_id TEXT NOT NULL REFERENCES cip.backtest_runs(run_id) ON DELETE RESTRICT,
    input_fingerprint CHAR(64) NOT NULL CHECK (input_fingerprint ~ '^[0-9a-f]{64}$'),
    result_fingerprint CHAR(64) NOT NULL CHECK (result_fingerprint ~ '^[0-9a-f]{64}$'),
    schema_version INTEGER NOT NULL CHECK (schema_version > 0),
    evidence_payload JSONB NOT NULL CHECK (jsonb_typeof(evidence_payload) = 'object'),
    evidence_sha256 CHAR(64) NOT NULL CHECK (evidence_sha256 ~ '^[0-9a-f]{64}$'),
    created_at TIMESTAMPTZ NOT NULL,
    FOREIGN KEY (experiment_id, schedule_fingerprint, window_id, execution_id)
        REFERENCES cip.experiment_walk_forward_window_test_executions(experiment_id, schedule_fingerprint, window_id, execution_id)
        ON DELETE RESTRICT
);

CREATE INDEX experiment_walk_forward_window_test_evidence_order
    ON cip.experiment_walk_forward_window_test_evidence(experiment_id, schedule_fingerprint, window_id);

CREATE TRIGGER experiment_walk_forward_window_test_evidence_immutable
BEFORE UPDATE OR DELETE ON cip.experiment_walk_forward_window_test_evidence
FOR EACH ROW EXECUTE FUNCTION cip.reject_experiment_record_mutation();
