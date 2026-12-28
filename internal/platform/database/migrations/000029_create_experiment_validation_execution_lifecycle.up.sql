CREATE TABLE cip.experiment_validation_evaluation_runs (
    experiment_id UUID NOT NULL,
    evaluation_id TEXT NOT NULL,
    job_id UUID NOT NULL,
    run_id TEXT NOT NULL,
    evaluation_role TEXT NOT NULL CHECK (evaluation_role IN (
        'development', 'validation', 'walk_forward_train',
        'walk_forward_validation', 'walk_forward_test', 'final_test'
    )),
    input_fingerprint CHAR(64) NOT NULL CHECK (input_fingerprint ~ '^[0-9a-f]{64}$'),
    created_at TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (experiment_id, evaluation_id),
    UNIQUE (job_id),
    UNIQUE (run_id),
    UNIQUE (experiment_id, evaluation_id, run_id),
    FOREIGN KEY (run_id) REFERENCES cip.backtest_runs(run_id)
        ON DELETE RESTRICT DEFERRABLE INITIALLY DEFERRED,
    FOREIGN KEY (experiment_id, evaluation_id)
        REFERENCES cip.experiment_validation_evaluation_manifests(experiment_id, evaluation_id)
        ON DELETE RESTRICT
);

-- A final-test run is globally unique per experiment, even if another
-- validation protocol is created later with a different protocol fingerprint.
CREATE UNIQUE INDEX experiment_validation_final_test_once
    ON cip.experiment_validation_evaluation_runs(experiment_id)
    WHERE evaluation_role = 'final_test';

CREATE TABLE cip.experiment_validation_execution_events (
    event_id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    experiment_id UUID NOT NULL,
    evaluation_id TEXT NOT NULL,
    job_id UUID NOT NULL,
    run_id TEXT NOT NULL,
    queue_attempt INTEGER NOT NULL CHECK (queue_attempt BETWEEN 1 AND 100),
    event_type TEXT NOT NULL CHECK (event_type IN (
        'started', 'retry_scheduled', 'succeeded', 'failed', 'cancelled'
    )),
    error_code TEXT,
    occurred_at TIMESTAMPTZ NOT NULL,
    FOREIGN KEY (experiment_id, evaluation_id, run_id)
        REFERENCES cip.experiment_validation_evaluation_runs(experiment_id, evaluation_id, run_id)
        ON DELETE RESTRICT,
    CHECK ((event_type IN ('failed', 'retry_scheduled') AND error_code IS NOT NULL
            AND length(error_code) BETWEEN 1 AND 200)
        OR (event_type NOT IN ('failed', 'retry_scheduled') AND error_code IS NULL)),
    UNIQUE (job_id, queue_attempt, event_type)
);

CREATE INDEX experiment_validation_execution_events_history
    ON cip.experiment_validation_execution_events(experiment_id, evaluation_id, event_id);

CREATE TRIGGER experiment_validation_execution_runs_immutable
BEFORE UPDATE OR DELETE ON cip.experiment_validation_evaluation_runs
FOR EACH ROW EXECUTE FUNCTION cip.reject_experiment_record_mutation();

CREATE TRIGGER experiment_validation_execution_events_append_only
BEFORE UPDATE OR DELETE ON cip.experiment_validation_execution_events
FOR EACH ROW EXECUTE FUNCTION cip.reject_experiment_record_mutation();
