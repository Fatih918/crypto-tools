CREATE TABLE cip.experiment_walk_forward_window_selections (
    experiment_id UUID NOT NULL,
    schedule_fingerprint CHAR(64) NOT NULL CHECK (schedule_fingerprint ~ '^[0-9a-f]{64}$'),
    window_id CHAR(64) NOT NULL CHECK (window_id ~ '^[0-9a-f]{64}$'),
    window_index INTEGER NOT NULL CHECK (window_index BETWEEN 0 AND 999),
    selection_fingerprint CHAR(64) NOT NULL CHECK (selection_fingerprint ~ '^[0-9a-f]{64}$'),
    plan_fingerprint CHAR(64) NOT NULL CHECK (plan_fingerprint ~ '^[0-9a-f]{64}$'),
    dataset_fingerprint CHAR(64) NOT NULL CHECK (dataset_fingerprint ~ '^[0-9a-f]{64}$'),
    artifact_schema_version INTEGER NOT NULL CHECK (artifact_schema_version > 0),
    artifact_payload JSONB NOT NULL CHECK (jsonb_typeof(artifact_payload) = 'object'),
    created_at TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (experiment_id, schedule_fingerprint, window_id),
    FOREIGN KEY (experiment_id, schedule_fingerprint, window_id)
        REFERENCES cip.experiment_walk_forward_windows(experiment_id, schedule_fingerprint, window_id)
        ON DELETE RESTRICT
);

CREATE INDEX experiment_walk_forward_window_selections_order
    ON cip.experiment_walk_forward_window_selections(experiment_id, schedule_fingerprint, window_index);

CREATE TRIGGER experiment_walk_forward_window_selections_immutable
BEFORE UPDATE OR DELETE ON cip.experiment_walk_forward_window_selections
FOR EACH ROW EXECUTE FUNCTION cip.reject_experiment_record_mutation();
