CREATE TABLE cip.experiment_submission_keys (
    idempotency_key TEXT PRIMARY KEY CHECK (length(btrim(idempotency_key)) BETWEEN 1 AND 200),
    experiment_id UUID NOT NULL REFERENCES cip.experiments(experiment_id) ON DELETE RESTRICT,
    fingerprint CHAR(64) NOT NULL CHECK (fingerprint ~ '^[0-9a-f]{64}$'),
    created_at TIMESTAMPTZ NOT NULL
);

CREATE INDEX experiment_submission_keys_experiment
    ON cip.experiment_submission_keys(experiment_id);

CREATE TRIGGER experiment_submission_keys_immutable
BEFORE UPDATE OR DELETE ON cip.experiment_submission_keys
FOR EACH ROW EXECUTE FUNCTION cip.reject_experiment_record_mutation();
