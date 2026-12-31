CREATE TABLE cip.experiment_validation_uncertainty_artifacts (
    experiment_id UUID NOT NULL,
    protocol_fingerprint CHAR(64) NOT NULL CHECK (protocol_fingerprint ~ '^[0-9a-f]{64}$'),
    evaluation_id TEXT NOT NULL CHECK (evaluation_id LIKE 'evaluation_%'),
    run_id TEXT NOT NULL,
    result_fingerprint CHAR(64) NOT NULL CHECK (result_fingerprint ~ '^[0-9a-f]{64}$'),
    dataset_fingerprint CHAR(64) NOT NULL CHECK (dataset_fingerprint ~ '^[0-9a-f]{64}$'),
    artifact_schema_version INTEGER NOT NULL CHECK (artifact_schema_version = 1),
    artifact_fingerprint CHAR(64) NOT NULL CHECK (artifact_fingerprint ~ '^[0-9a-f]{64}$'),
    artifact_payload JSONB NOT NULL CHECK (jsonb_typeof(artifact_payload) = 'object'),
    artifact_sha256 CHAR(64) NOT NULL CHECK (artifact_sha256 ~ '^[0-9a-f]{64}$'),
    created_at TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (experiment_id, protocol_fingerprint),
    FOREIGN KEY (experiment_id, protocol_fingerprint)
        REFERENCES cip.experiment_validation_protocols(experiment_id, protocol_fingerprint) ON DELETE RESTRICT,
    FOREIGN KEY (experiment_id, evaluation_id)
        REFERENCES cip.experiment_validation_evaluation_manifests(experiment_id, evaluation_id) ON DELETE RESTRICT,
    FOREIGN KEY (run_id)
        REFERENCES cip.backtest_run_results(run_id) ON DELETE RESTRICT
);

CREATE TRIGGER experiment_validation_uncertainty_immutable
BEFORE UPDATE OR DELETE ON cip.experiment_validation_uncertainty_artifacts
FOR EACH ROW EXECUTE FUNCTION cip.reject_experiment_record_mutation();
