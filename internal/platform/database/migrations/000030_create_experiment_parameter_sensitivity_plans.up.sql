CREATE TABLE cip.experiment_parameter_sensitivity_plans (
    experiment_id UUID NOT NULL REFERENCES cip.experiments(experiment_id) ON DELETE RESTRICT,
    sensitivity_fingerprint CHAR(64) NOT NULL CHECK (sensitivity_fingerprint ~ '^[0-9a-f]{64}$'),
    source_plan_fingerprint CHAR(64) NOT NULL CHECK (source_plan_fingerprint ~ '^[0-9a-f]{64}$'),
    selection_artifact_fingerprint CHAR(64) NOT NULL CHECK (selection_artifact_fingerprint ~ '^[0-9a-f]{64}$'),
    dataset_fingerprint CHAR(64) NOT NULL CHECK (dataset_fingerprint ~ '^[0-9a-f]{64}$'),
    baseline_trial_id TEXT NOT NULL REFERENCES cip.experiment_trials(trial_id) ON DELETE RESTRICT,
    candidate_count INTEGER NOT NULL CHECK (candidate_count BETWEEN 1 AND 16),
    schema_version INTEGER NOT NULL CHECK (schema_version > 0),
    plan_payload JSONB NOT NULL CHECK (jsonb_typeof(plan_payload) = 'object'),
    plan_sha256 CHAR(64) NOT NULL CHECK (plan_sha256 ~ '^[0-9a-f]{64}$'),
    created_at TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (experiment_id, sensitivity_fingerprint),
    UNIQUE (experiment_id, selection_artifact_fingerprint, sensitivity_fingerprint),
    FOREIGN KEY (experiment_id, selection_artifact_fingerprint)
        REFERENCES cip.experiment_selection_artifacts(experiment_id, artifact_fingerprint) ON DELETE RESTRICT
);

CREATE TABLE cip.experiment_parameter_sensitivity_candidates (
    experiment_id UUID NOT NULL,
    sensitivity_fingerprint CHAR(64) NOT NULL,
    candidate_id TEXT NOT NULL,
    ordinal INTEGER NOT NULL CHECK (ordinal >= 0),
    parameter_name TEXT NOT NULL,
    direction TEXT NOT NULL CHECK (direction IN ('lower', 'upper')),
    parameter_fingerprint CHAR(64) NOT NULL CHECK (parameter_fingerprint ~ '^[0-9a-f]{64}$'),
    input_fingerprint CHAR(64) NOT NULL CHECK (input_fingerprint ~ '^[0-9a-f]{64}$'),
    parameters JSONB NOT NULL CHECK (jsonb_typeof(parameters) = 'object'),
    candidate_payload JSONB NOT NULL CHECK (jsonb_typeof(candidate_payload) = 'object'),
    PRIMARY KEY (experiment_id, sensitivity_fingerprint, candidate_id),
    UNIQUE (experiment_id, sensitivity_fingerprint, ordinal),
    FOREIGN KEY (experiment_id, sensitivity_fingerprint)
        REFERENCES cip.experiment_parameter_sensitivity_plans(experiment_id, sensitivity_fingerprint) ON DELETE RESTRICT
);

CREATE INDEX experiment_parameter_sensitivity_candidates_order
    ON cip.experiment_parameter_sensitivity_candidates(experiment_id, sensitivity_fingerprint, ordinal);

CREATE TRIGGER experiment_parameter_sensitivity_plans_immutable
BEFORE UPDATE OR DELETE ON cip.experiment_parameter_sensitivity_plans
FOR EACH ROW EXECUTE FUNCTION cip.reject_experiment_record_mutation();

CREATE TRIGGER experiment_parameter_sensitivity_candidates_immutable
BEFORE UPDATE OR DELETE ON cip.experiment_parameter_sensitivity_candidates
FOR EACH ROW EXECUTE FUNCTION cip.reject_experiment_record_mutation();
