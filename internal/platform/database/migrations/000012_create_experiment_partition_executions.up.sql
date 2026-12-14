CREATE TABLE cip.experiment_partition_executions (
    partition_execution_id TEXT PRIMARY KEY CHECK (length(btrim(partition_execution_id)) > 0),
    experiment_id UUID NOT NULL REFERENCES cip.experiments(experiment_id) ON DELETE RESTRICT,
    trial_id TEXT NOT NULL REFERENCES cip.experiment_trials(trial_id) ON DELETE RESTRICT,
    partition_name TEXT NOT NULL CHECK (partition_name IN ('train', 'validation')),
    plan_fingerprint CHAR(64) NOT NULL CHECK (plan_fingerprint ~ '^[0-9a-f]{64}$'),
    dataset_fingerprint CHAR(64) NOT NULL CHECK (dataset_fingerprint ~ '^[0-9a-f]{64}$'),
    split_fingerprint CHAR(64) NOT NULL CHECK (split_fingerprint ~ '^[0-9a-f]{64}$'),
    input_fingerprint CHAR(64) NOT NULL CHECK (input_fingerprint ~ '^[0-9a-f]{64}$'),
    range_start TIMESTAMPTZ NOT NULL,
    range_end TIMESTAMPTZ NOT NULL CHECK (range_end > range_start),
    candle_count BIGINT NOT NULL CHECK (candle_count > 0),
    execution_payload JSONB NOT NULL CHECK (jsonb_typeof(execution_payload) = 'object'),
    split_payload JSONB NOT NULL CHECK (jsonb_typeof(split_payload) = 'object'),
    created_at TIMESTAMPTZ NOT NULL,
    CHECK (partition_execution_id LIKE 'partition_%'),
    UNIQUE (experiment_id, trial_id, partition_name, split_fingerprint)
);

CREATE INDEX experiment_partition_executions_trial
    ON cip.experiment_partition_executions(experiment_id, trial_id, partition_name);

CREATE TRIGGER experiment_partition_executions_immutable
BEFORE UPDATE OR DELETE ON cip.experiment_partition_executions
FOR EACH ROW EXECUTE FUNCTION cip.reject_experiment_record_mutation();
