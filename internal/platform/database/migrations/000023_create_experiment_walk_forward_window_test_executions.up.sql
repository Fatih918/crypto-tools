CREATE TABLE cip.experiment_walk_forward_window_test_executions (
    execution_id TEXT PRIMARY KEY CHECK (execution_id LIKE 'walk_forward_test_%'),
    experiment_id UUID NOT NULL REFERENCES cip.experiments(experiment_id) ON DELETE RESTRICT,
    schedule_fingerprint CHAR(64) NOT NULL CHECK (schedule_fingerprint ~ '^[0-9a-f]{64}$'),
    window_id CHAR(64) NOT NULL CHECK (window_id ~ '^[0-9a-f]{64}$'),
    window_index INTEGER NOT NULL CHECK (window_index BETWEEN 0 AND 999),
    selection_fingerprint CHAR(64) NOT NULL CHECK (selection_fingerprint ~ '^[0-9a-f]{64}$'),
    selected_trial_id TEXT NOT NULL REFERENCES cip.experiment_trials(trial_id) ON DELETE RESTRICT,
    plan_fingerprint CHAR(64) NOT NULL CHECK (plan_fingerprint ~ '^[0-9a-f]{64}$'),
    dataset_fingerprint CHAR(64) NOT NULL CHECK (dataset_fingerprint ~ '^[0-9a-f]{64}$'),
    strategy_fingerprint CHAR(64) NOT NULL CHECK (strategy_fingerprint ~ '^[0-9a-f]{64}$'),
    engine_version TEXT NOT NULL CHECK (length(btrim(engine_version)) > 0),
    metric_version TEXT NOT NULL CHECK (length(btrim(metric_version)) > 0),
    execution_cost_fingerprint CHAR(64) NOT NULL CHECK (execution_cost_fingerprint ~ '^[0-9a-f]{64}$'),
    split_fingerprint CHAR(64) NOT NULL CHECK (split_fingerprint ~ '^[0-9a-f]{64}$'),
    leakage_safe_split_fingerprint CHAR(64) NOT NULL CHECK (leakage_safe_split_fingerprint ~ '^[0-9a-f]{64}$'),
    input_fingerprint CHAR(64) NOT NULL CHECK (input_fingerprint ~ '^[0-9a-f]{64}$'),
    test_range_start TIMESTAMPTZ NOT NULL,
    test_range_end TIMESTAMPTZ NOT NULL CHECK (test_range_end > test_range_start),
    candle_count BIGINT NOT NULL CHECK (candle_count > 0),
    execution_fingerprint CHAR(64) NOT NULL CHECK (execution_fingerprint ~ '^[0-9a-f]{64}$'),
    execution_payload JSONB NOT NULL CHECK (jsonb_typeof(execution_payload) = 'object'),
    created_at TIMESTAMPTZ NOT NULL,
    UNIQUE (experiment_id, schedule_fingerprint, window_id),
    UNIQUE (experiment_id, schedule_fingerprint, window_id, execution_id),
    FOREIGN KEY (experiment_id, schedule_fingerprint, window_id)
        REFERENCES cip.experiment_walk_forward_windows(experiment_id, schedule_fingerprint, window_id)
        ON DELETE RESTRICT,
    FOREIGN KEY (experiment_id, schedule_fingerprint, window_id)
        REFERENCES cip.experiment_walk_forward_window_selections(experiment_id, schedule_fingerprint, window_id)
        ON DELETE RESTRICT
);

CREATE INDEX experiment_walk_forward_window_test_executions_order
    ON cip.experiment_walk_forward_window_test_executions(experiment_id, schedule_fingerprint, window_index);

CREATE TRIGGER experiment_walk_forward_window_test_executions_immutable
BEFORE UPDATE OR DELETE ON cip.experiment_walk_forward_window_test_executions
FOR EACH ROW EXECUTE FUNCTION cip.reject_experiment_record_mutation();
