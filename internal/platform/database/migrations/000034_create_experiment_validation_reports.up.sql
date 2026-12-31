CREATE TABLE cip.experiment_validation_reports (
    experiment_id UUID NOT NULL,
    protocol_fingerprint CHAR(64) NOT NULL
        CHECK (protocol_fingerprint ~ '^[0-9a-f]{64}$'),
    artifact_schema_version INTEGER NOT NULL CHECK (artifact_schema_version > 0),
    artifact_fingerprint CHAR(64) NOT NULL
        CHECK (artifact_fingerprint ~ '^[0-9a-f]{64}$'),
    promotion_eligible BOOLEAN NOT NULL,
    artifact_payload JSONB NOT NULL
        CHECK (jsonb_typeof(artifact_payload) = 'object'),
    artifact_sha256 CHAR(64) NOT NULL
        CHECK (artifact_sha256 ~ '^[0-9a-f]{64}$'),
    created_at TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (experiment_id, protocol_fingerprint, artifact_fingerprint),
    FOREIGN KEY (experiment_id, protocol_fingerprint)
        REFERENCES cip.experiment_validation_protocols(experiment_id, protocol_fingerprint)
        ON DELETE RESTRICT
);

CREATE INDEX experiment_validation_reports_created
    ON cip.experiment_validation_reports(experiment_id, protocol_fingerprint, created_at DESC, artifact_fingerprint DESC);

CREATE TRIGGER experiment_validation_reports_immutable
BEFORE UPDATE OR DELETE ON cip.experiment_validation_reports
FOR EACH ROW EXECUTE FUNCTION cip.reject_experiment_record_mutation();
