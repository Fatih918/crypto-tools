CREATE TABLE cip.experiment_test_partition_executions (
    test_partition_execution_id TEXT PRIMARY KEY CHECK (length(btrim(test_partition_execution_id)) > 0),
    experiment_id UUID NOT NULL REFERENCES cip.experiments(experiment_id) ON DELETE RESTRICT,
    artifact_fingerprint CHAR(64) NOT NULL CHECK (artifact_fingerprint ~ '^[0-9a-f]{64}$'),
    selected_trial_id TEXT NOT NULL REFERENCES cip.experiment_trials(trial_id) ON DELETE RESTRICT,
    plan_fingerprint CHAR(64) NOT NULL CHECK (plan_fingerprint ~ '^[0-9a-f]{64}$'),
    dataset_fingerprint CHAR(64) NOT NULL CHECK (dataset_fingerprint ~ '^[0-9a-f]{64}$'),
    split_fingerprint CHAR(64) NOT NULL CHECK (split_fingerprint ~ '^[0-9a-f]{64}$'),
    input_fingerprint CHAR(64) NOT NULL CHECK (input_fingerprint ~ '^[0-9a-f]{64}$'),
    range_start TIMESTAMPTZ NOT NULL,
    range_end TIMESTAMPTZ NOT NULL CHECK (range_end > range_start),
    candle_count BIGINT NOT NULL CHECK (candle_count > 0),
    execution_payload JSONB NOT NULL CHECK (jsonb_typeof(execution_payload) = 'object'),
    created_at TIMESTAMPTZ NOT NULL,
    CHECK (test_partition_execution_id LIKE 'test_partition_%'),
    FOREIGN KEY (experiment_id, artifact_fingerprint)
        REFERENCES cip.experiment_selection_artifacts(experiment_id, artifact_fingerprint)
        ON DELETE RESTRICT,
    UNIQUE (experiment_id, artifact_fingerprint)
);

CREATE INDEX experiment_test_partition_executions_selected
    ON cip.experiment_test_partition_executions(experiment_id, selected_trial_id, created_at DESC);

CREATE TRIGGER experiment_test_partition_executions_immutable
BEFORE UPDATE OR DELETE ON cip.experiment_test_partition_executions
FOR EACH ROW EXECUTE FUNCTION cip.reject_experiment_record_mutation();
