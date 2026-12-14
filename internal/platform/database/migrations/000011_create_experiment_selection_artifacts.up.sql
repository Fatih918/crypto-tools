CREATE TABLE cip.experiment_selection_artifacts (
    experiment_id UUID NOT NULL REFERENCES cip.experiments(experiment_id) ON DELETE RESTRICT,
    artifact_fingerprint CHAR(64) NOT NULL CHECK (artifact_fingerprint ~ '^[0-9a-f]{64}$'),
    selection_fingerprint CHAR(64) NOT NULL CHECK (selection_fingerprint ~ '^[0-9a-f]{64}$'),
    plan_fingerprint CHAR(64) NOT NULL CHECK (plan_fingerprint ~ '^[0-9a-f]{64}$'),
    dataset_fingerprint CHAR(64) NOT NULL CHECK (dataset_fingerprint ~ '^[0-9a-f]{64}$'),
    leakage_safe_split_fingerprint CHAR(64) NOT NULL CHECK (leakage_safe_split_fingerprint ~ '^[0-9a-f]{64}$'),
    selected_trial_id TEXT REFERENCES cip.experiment_trials(trial_id) ON DELETE RESTRICT,
    candidate_count INTEGER NOT NULL CHECK (candidate_count BETWEEN 1 AND 256),
    artifact_schema_version INTEGER NOT NULL CHECK (artifact_schema_version > 0),
    artifact_payload JSONB NOT NULL CHECK (jsonb_typeof(artifact_payload) = 'object'),
    created_at TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (experiment_id, artifact_fingerprint),
    UNIQUE (experiment_id, selection_fingerprint)
);

CREATE INDEX experiment_selection_artifacts_created
    ON cip.experiment_selection_artifacts(experiment_id, created_at DESC, artifact_fingerprint);

CREATE TRIGGER experiment_selection_artifacts_immutable
BEFORE UPDATE OR DELETE ON cip.experiment_selection_artifacts
FOR EACH ROW EXECUTE FUNCTION cip.reject_experiment_record_mutation();
