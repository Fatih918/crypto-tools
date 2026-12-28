CREATE TABLE cip.experiment_parameter_sensitivity_execution_manifests (
    experiment_id UUID NOT NULL,
    sensitivity_fingerprint CHAR(64) NOT NULL CHECK (sensitivity_fingerprint ~ '^[0-9a-f]{64}$'),
    candidate_id TEXT NOT NULL,
    execution_id TEXT NOT NULL,
    manifest_fingerprint CHAR(64) NOT NULL CHECK (manifest_fingerprint ~ '^[0-9a-f]{64}$'),
    input_fingerprint CHAR(64) NOT NULL CHECK (input_fingerprint ~ '^[0-9a-f]{64}$'),
    schema_version INTEGER NOT NULL CHECK (schema_version = 1),
    manifest_payload JSONB NOT NULL,
    manifest_sha256 CHAR(64) NOT NULL CHECK (manifest_sha256 ~ '^[0-9a-f]{64}$'),
    created_at TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (experiment_id, sensitivity_fingerprint, candidate_id),
    UNIQUE (execution_id),
    UNIQUE (experiment_id, sensitivity_fingerprint, candidate_id, execution_id),
    FOREIGN KEY (experiment_id, sensitivity_fingerprint, candidate_id)
        REFERENCES cip.experiment_parameter_sensitivity_candidates(experiment_id, sensitivity_fingerprint, candidate_id)
        ON DELETE RESTRICT
);

CREATE TABLE cip.experiment_parameter_sensitivity_execution_runs (
    experiment_id UUID NOT NULL,
    sensitivity_fingerprint CHAR(64) NOT NULL,
    candidate_id TEXT NOT NULL,
    execution_id TEXT NOT NULL,
    job_id UUID NOT NULL,
    run_id TEXT NOT NULL,
    input_fingerprint CHAR(64) NOT NULL CHECK (input_fingerprint ~ '^[0-9a-f]{64}$'),
    created_at TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (experiment_id, sensitivity_fingerprint, candidate_id),
    UNIQUE (job_id),
    UNIQUE (run_id),
    FOREIGN KEY (experiment_id, sensitivity_fingerprint, candidate_id, execution_id)
        REFERENCES cip.experiment_parameter_sensitivity_execution_manifests(experiment_id, sensitivity_fingerprint, candidate_id, execution_id)
        ON DELETE RESTRICT,
    FOREIGN KEY (run_id) REFERENCES cip.backtest_runs(run_id)
        ON DELETE RESTRICT DEFERRABLE INITIALLY DEFERRED
);

CREATE TABLE cip.experiment_parameter_sensitivity_execution_events (
    event_id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    experiment_id UUID NOT NULL,
    sensitivity_fingerprint CHAR(64) NOT NULL,
    candidate_id TEXT NOT NULL,
    execution_id TEXT NOT NULL,
    job_id UUID NOT NULL,
    run_id TEXT NOT NULL,
    queue_attempt INTEGER NOT NULL CHECK (queue_attempt BETWEEN 1 AND 100),
    event_type TEXT NOT NULL CHECK (event_type IN ('started','retry_scheduled','succeeded','failed','cancelled')),
    error_code TEXT,
    occurred_at TIMESTAMPTZ NOT NULL,
    FOREIGN KEY (experiment_id, sensitivity_fingerprint, candidate_id, execution_id)
        REFERENCES cip.experiment_parameter_sensitivity_execution_manifests(experiment_id, sensitivity_fingerprint, candidate_id, execution_id)
        ON DELETE RESTRICT,
    FOREIGN KEY (run_id) REFERENCES cip.backtest_runs(run_id) ON DELETE RESTRICT,
    CHECK ((event_type IN ('failed','retry_scheduled') AND error_code IS NOT NULL AND length(error_code) BETWEEN 1 AND 200)
        OR (event_type NOT IN ('failed','retry_scheduled') AND error_code IS NULL)),
    UNIQUE (job_id, queue_attempt, event_type)
);

CREATE INDEX experiment_parameter_sensitivity_execution_events_history
    ON cip.experiment_parameter_sensitivity_execution_events(experiment_id, sensitivity_fingerprint, candidate_id, event_id);

CREATE TRIGGER experiment_parameter_sensitivity_execution_manifests_immutable
BEFORE UPDATE OR DELETE ON cip.experiment_parameter_sensitivity_execution_manifests
FOR EACH ROW EXECUTE FUNCTION cip.reject_experiment_record_mutation();

CREATE TRIGGER experiment_parameter_sensitivity_execution_runs_immutable
BEFORE UPDATE OR DELETE ON cip.experiment_parameter_sensitivity_execution_runs
FOR EACH ROW EXECUTE FUNCTION cip.reject_experiment_record_mutation();

CREATE TRIGGER experiment_parameter_sensitivity_execution_events_append_only
BEFORE UPDATE OR DELETE ON cip.experiment_parameter_sensitivity_execution_events
FOR EACH ROW EXECUTE FUNCTION cip.reject_experiment_record_mutation();

CREATE TABLE cip.experiment_parameter_sensitivity_execution_attempts (
    experiment_id UUID NOT NULL,
    sensitivity_fingerprint CHAR(64) NOT NULL,
    candidate_id TEXT NOT NULL,
    attempt_number INTEGER NOT NULL CHECK (attempt_number BETWEEN 1 AND 1000),
    outcome TEXT NOT NULL CHECK (outcome IN ('accepted','failed')),
    job_id UUID,
    error_code TEXT,
    occurred_at TIMESTAMPTZ NOT NULL,
    attempt_payload JSONB NOT NULL,
    attempt_sha256 CHAR(64) NOT NULL CHECK (attempt_sha256 ~ '^[0-9a-f]{64}$'),
    PRIMARY KEY (experiment_id,sensitivity_fingerprint,candidate_id,attempt_number),
    UNIQUE (job_id),
    FOREIGN KEY (experiment_id,sensitivity_fingerprint,candidate_id)
        REFERENCES cip.experiment_parameter_sensitivity_execution_manifests(experiment_id,sensitivity_fingerprint,candidate_id)
        ON DELETE RESTRICT,
    CHECK ((outcome='accepted' AND job_id IS NOT NULL AND error_code IS NULL)
        OR (outcome='failed' AND job_id IS NULL AND error_code IS NOT NULL AND length(error_code) BETWEEN 1 AND 200))
);

CREATE TRIGGER experiment_parameter_sensitivity_execution_attempts_append_only
BEFORE UPDATE OR DELETE ON cip.experiment_parameter_sensitivity_execution_attempts
FOR EACH ROW EXECUTE FUNCTION cip.reject_experiment_record_mutation();
