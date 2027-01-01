CREATE TABLE cip.experiment_parameter_interaction_plans (
    experiment_id UUID NOT NULL REFERENCES cip.experiments(experiment_id) ON DELETE RESTRICT,
    interaction_fingerprint CHAR(64) NOT NULL CHECK (interaction_fingerprint ~ '^[0-9a-f]{64}$'),
    source_sensitivity_fingerprint CHAR(64) NOT NULL CHECK (source_sensitivity_fingerprint ~ '^[0-9a-f]{64}$'),
    dataset_fingerprint CHAR(64) NOT NULL CHECK (dataset_fingerprint ~ '^[0-9a-f]{64}$'),
    candidate_count INTEGER NOT NULL CHECK (candidate_count BETWEEN 1 AND 32),
    pair_count INTEGER NOT NULL CHECK (pair_count BETWEEN 1 AND 8),
    schema_version INTEGER NOT NULL CHECK (schema_version > 0),
    plan_payload JSONB NOT NULL CHECK (jsonb_typeof(plan_payload) = 'object'),
    plan_sha256 CHAR(64) NOT NULL CHECK (plan_sha256 ~ '^[0-9a-f]{64}$'),
    created_at TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (experiment_id, interaction_fingerprint),
    FOREIGN KEY (experiment_id, source_sensitivity_fingerprint)
        REFERENCES cip.experiment_parameter_sensitivity_plans(experiment_id, sensitivity_fingerprint)
        ON DELETE RESTRICT
);

CREATE TABLE cip.experiment_parameter_interaction_pairs (
    experiment_id UUID NOT NULL,
    interaction_fingerprint CHAR(64) NOT NULL,
    ordinal INTEGER NOT NULL CHECK (ordinal >= 0 AND ordinal < 8),
    first_parameter TEXT NOT NULL,
    second_parameter TEXT NOT NULL,
    PRIMARY KEY (experiment_id, interaction_fingerprint, ordinal),
    UNIQUE (experiment_id, interaction_fingerprint, first_parameter, second_parameter),
    CHECK (first_parameter < second_parameter),
    FOREIGN KEY (experiment_id, interaction_fingerprint)
        REFERENCES cip.experiment_parameter_interaction_plans(experiment_id, interaction_fingerprint)
        ON DELETE RESTRICT
);

CREATE TABLE cip.experiment_parameter_interaction_candidates (
    experiment_id UUID NOT NULL,
    interaction_fingerprint CHAR(64) NOT NULL,
    candidate_id TEXT NOT NULL,
    ordinal INTEGER NOT NULL CHECK (ordinal >= 0 AND ordinal < 32),
    first_parameter TEXT NOT NULL,
    first_direction TEXT NOT NULL CHECK (first_direction IN ('lower', 'upper')),
    second_parameter TEXT NOT NULL,
    second_direction TEXT NOT NULL CHECK (second_direction IN ('lower', 'upper')),
    parameter_fingerprint CHAR(64) NOT NULL CHECK (parameter_fingerprint ~ '^[0-9a-f]{64}$'),
    input_fingerprint CHAR(64) NOT NULL CHECK (input_fingerprint ~ '^[0-9a-f]{64}$'),
    parameters JSONB NOT NULL CHECK (jsonb_typeof(parameters) = 'object'),
    candidate_payload JSONB NOT NULL CHECK (jsonb_typeof(candidate_payload) = 'object'),
    PRIMARY KEY (experiment_id, interaction_fingerprint, candidate_id),
    UNIQUE (experiment_id, interaction_fingerprint, ordinal),
    FOREIGN KEY (experiment_id, interaction_fingerprint)
        REFERENCES cip.experiment_parameter_interaction_plans(experiment_id, interaction_fingerprint)
        ON DELETE RESTRICT
);

CREATE INDEX experiment_parameter_interaction_candidates_order
    ON cip.experiment_parameter_interaction_candidates(experiment_id, interaction_fingerprint, ordinal);

CREATE TRIGGER experiment_parameter_interaction_plans_immutable
BEFORE UPDATE OR DELETE ON cip.experiment_parameter_interaction_plans
FOR EACH ROW EXECUTE FUNCTION cip.reject_experiment_record_mutation();

CREATE TRIGGER experiment_parameter_interaction_pairs_immutable
BEFORE UPDATE OR DELETE ON cip.experiment_parameter_interaction_pairs
FOR EACH ROW EXECUTE FUNCTION cip.reject_experiment_record_mutation();

CREATE TRIGGER experiment_parameter_interaction_candidates_immutable
BEFORE UPDATE OR DELETE ON cip.experiment_parameter_interaction_candidates
FOR EACH ROW EXECUTE FUNCTION cip.reject_experiment_record_mutation();
