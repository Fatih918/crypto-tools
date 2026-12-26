CREATE TABLE cip.experiment_walk_forward_schedules (
    experiment_id UUID NOT NULL REFERENCES cip.experiments(experiment_id) ON DELETE RESTRICT,
    schedule_fingerprint CHAR(64) NOT NULL CHECK (schedule_fingerprint ~ '^[0-9a-f]{64}$'),
    schedule_schema_version INTEGER NOT NULL CHECK (schedule_schema_version > 0),
    dataset_fingerprint CHAR(64) NOT NULL CHECK (dataset_fingerprint ~ '^[0-9a-f]{64}$'),
    window_count INTEGER NOT NULL CHECK (window_count BETWEEN 0 AND 1000),
    skipped_window_count INTEGER NOT NULL CHECK (skipped_window_count BETWEEN 0 AND 1000),
    schedule_payload JSONB NOT NULL CHECK (jsonb_typeof(schedule_payload) = 'object'),
    created_at TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (experiment_id, schedule_fingerprint)
);

CREATE INDEX experiment_walk_forward_schedules_created
    ON cip.experiment_walk_forward_schedules(experiment_id, created_at DESC);

CREATE TABLE cip.experiment_walk_forward_windows (
    experiment_id UUID NOT NULL,
    schedule_fingerprint CHAR(64) NOT NULL,
    window_id CHAR(64) NOT NULL CHECK (window_id ~ '^[0-9a-f]{64}$'),
    window_index INTEGER NOT NULL CHECK (window_index BETWEEN 0 AND 999),
    window_start TIMESTAMPTZ NOT NULL,
    window_end TIMESTAMPTZ NOT NULL,
    test_start TIMESTAMPTZ NOT NULL,
    test_end TIMESTAMPTZ NOT NULL,
    window_payload JSONB NOT NULL CHECK (jsonb_typeof(window_payload) = 'object'),
    created_at TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (experiment_id, schedule_fingerprint, window_id),
    UNIQUE (experiment_id, schedule_fingerprint, window_index),
    FOREIGN KEY (experiment_id, schedule_fingerprint)
        REFERENCES cip.experiment_walk_forward_schedules(experiment_id, schedule_fingerprint)
        ON DELETE RESTRICT,
    CHECK (window_start < window_end),
    CHECK (test_start < test_end)
);

CREATE INDEX experiment_walk_forward_windows_order
    ON cip.experiment_walk_forward_windows(experiment_id, schedule_fingerprint, window_index);

CREATE TRIGGER experiment_walk_forward_schedules_immutable
BEFORE UPDATE OR DELETE ON cip.experiment_walk_forward_schedules
FOR EACH ROW EXECUTE FUNCTION cip.reject_experiment_record_mutation();

CREATE TRIGGER experiment_walk_forward_windows_immutable
BEFORE UPDATE OR DELETE ON cip.experiment_walk_forward_windows
FOR EACH ROW EXECUTE FUNCTION cip.reject_experiment_record_mutation();
