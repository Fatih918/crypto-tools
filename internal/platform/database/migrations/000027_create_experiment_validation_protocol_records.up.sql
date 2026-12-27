CREATE TABLE cip.experiment_validation_protocols (
    experiment_id UUID NOT NULL REFERENCES cip.experiments(experiment_id) ON DELETE RESTRICT,
    protocol_fingerprint CHAR(64) NOT NULL CHECK (protocol_fingerprint ~ '^[0-9a-f]{64}$'),
    schema_version INTEGER NOT NULL CHECK (schema_version > 0),
    protocol_payload JSONB NOT NULL CHECK (jsonb_typeof(protocol_payload) = 'object'),
    protocol_sha256 CHAR(64) NOT NULL CHECK (protocol_sha256 ~ '^[0-9a-f]{64}$'),
    created_at TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (experiment_id, protocol_fingerprint)
);

CREATE INDEX experiment_validation_protocols_created
    ON cip.experiment_validation_protocols(experiment_id, created_at DESC);

CREATE TABLE cip.experiment_validation_evaluation_manifests (
    experiment_id UUID NOT NULL,
    evaluation_id TEXT NOT NULL CHECK (evaluation_id LIKE 'evaluation_%'),
    protocol_fingerprint CHAR(64) NOT NULL CHECK (protocol_fingerprint ~ '^[0-9a-f]{64}$'),
    window_id TEXT NOT NULL CHECK (length(window_id) BETWEEN 1 AND 200),
    evaluation_role TEXT NOT NULL CHECK (evaluation_role IN (
        'development', 'validation', 'walk_forward_train',
        'walk_forward_validation', 'walk_forward_test', 'final_test'
    )),
    manifest_fingerprint CHAR(64) NOT NULL CHECK (manifest_fingerprint ~ '^[0-9a-f]{64}$'),
    schema_version INTEGER NOT NULL CHECK (schema_version > 0),
    manifest_payload JSONB NOT NULL CHECK (jsonb_typeof(manifest_payload) = 'object'),
    manifest_sha256 CHAR(64) NOT NULL CHECK (manifest_sha256 ~ '^[0-9a-f]{64}$'),
    created_at TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (experiment_id, evaluation_id),
    UNIQUE (experiment_id, protocol_fingerprint, window_id, evaluation_role),
    FOREIGN KEY (experiment_id, protocol_fingerprint)
        REFERENCES cip.experiment_validation_protocols(experiment_id, protocol_fingerprint)
        ON DELETE RESTRICT
);

CREATE INDEX experiment_validation_manifests_protocol
    ON cip.experiment_validation_evaluation_manifests(experiment_id, protocol_fingerprint);

CREATE TABLE cip.experiment_validation_evaluation_attempts (
    experiment_id UUID NOT NULL,
    evaluation_id TEXT NOT NULL,
    attempt_number INTEGER NOT NULL CHECK (attempt_number BETWEEN 1 AND 1000),
    outcome TEXT NOT NULL CHECK (outcome IN ('accepted', 'failed', 'cancelled')),
    error_code TEXT,
    occurred_at TIMESTAMPTZ NOT NULL,
    attempt_fingerprint CHAR(64) NOT NULL CHECK (attempt_fingerprint ~ '^[0-9a-f]{64}$'),
    attempt_payload JSONB NOT NULL CHECK (jsonb_typeof(attempt_payload) = 'object'),
    attempt_sha256 CHAR(64) NOT NULL CHECK (attempt_sha256 ~ '^[0-9a-f]{64}$'),
    PRIMARY KEY (experiment_id, evaluation_id, attempt_number),
    FOREIGN KEY (experiment_id, evaluation_id)
        REFERENCES cip.experiment_validation_evaluation_manifests(experiment_id, evaluation_id)
        ON DELETE RESTRICT,
    CHECK ((outcome = 'failed' AND error_code IS NOT NULL AND length(error_code) BETWEEN 1 AND 200)
        OR (outcome <> 'failed' AND error_code IS NULL))
);

CREATE INDEX experiment_validation_attempts_history
    ON cip.experiment_validation_evaluation_attempts(experiment_id, evaluation_id, attempt_number);

CREATE TRIGGER experiment_validation_protocols_immutable
BEFORE UPDATE OR DELETE ON cip.experiment_validation_protocols
FOR EACH ROW EXECUTE FUNCTION cip.reject_experiment_record_mutation();

CREATE TRIGGER experiment_validation_manifests_immutable
BEFORE UPDATE OR DELETE ON cip.experiment_validation_evaluation_manifests
FOR EACH ROW EXECUTE FUNCTION cip.reject_experiment_record_mutation();

CREATE TRIGGER experiment_validation_attempts_append_only
BEFORE UPDATE OR DELETE ON cip.experiment_validation_evaluation_attempts
FOR EACH ROW EXECUTE FUNCTION cip.reject_experiment_record_mutation();
