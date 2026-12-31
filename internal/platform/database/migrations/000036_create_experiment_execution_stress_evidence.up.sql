CREATE TABLE cip.experiment_execution_stress_evidence (
    experiment_id UUID NOT NULL REFERENCES cip.experiments(experiment_id) ON DELETE RESTRICT,
    plan_fingerprint CHAR(64) NOT NULL CHECK (plan_fingerprint ~ '^[0-9a-f]{64}$'),
    baseline_run_id TEXT NOT NULL REFERENCES cip.backtest_runs(run_id) ON DELETE RESTRICT,
    artifact_schema_version INTEGER NOT NULL CHECK (artifact_schema_version = 1),
    artifact_fingerprint CHAR(64) NOT NULL CHECK (artifact_fingerprint ~ '^[0-9a-f]{64}$'),
    artifact_payload JSONB NOT NULL CHECK (jsonb_typeof(artifact_payload) = 'object'),
    artifact_sha256 CHAR(64) NOT NULL CHECK (artifact_sha256 ~ '^[0-9a-f]{64}$'),
    created_at TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (experiment_id, plan_fingerprint),
    UNIQUE (experiment_id, artifact_fingerprint)
);

CREATE INDEX experiment_execution_stress_evidence_baseline_idx
    ON cip.experiment_execution_stress_evidence (baseline_run_id);

CREATE TRIGGER experiment_execution_stress_evidence_immutable
BEFORE UPDATE OR DELETE ON cip.experiment_execution_stress_evidence
FOR EACH ROW EXECUTE FUNCTION cip.reject_experiment_record_mutation();

CREATE TABLE cip.experiment_execution_stress_evidence_scenarios (
    experiment_id UUID NOT NULL,
    plan_fingerprint CHAR(64) NOT NULL,
    ordinal INTEGER NOT NULL CHECK (ordinal >= 0 AND ordinal < 16),
    scenario_id TEXT NOT NULL,
    run_id TEXT NOT NULL REFERENCES cip.backtest_runs(run_id) ON DELETE RESTRICT,
    PRIMARY KEY (experiment_id, plan_fingerprint, ordinal),
    UNIQUE (experiment_id, plan_fingerprint, scenario_id),
    FOREIGN KEY (experiment_id, plan_fingerprint)
        REFERENCES cip.experiment_execution_stress_evidence(experiment_id, plan_fingerprint) ON DELETE RESTRICT
);

CREATE TRIGGER experiment_execution_stress_evidence_scenarios_immutable
BEFORE UPDATE OR DELETE ON cip.experiment_execution_stress_evidence_scenarios
FOR EACH ROW EXECUTE FUNCTION cip.reject_experiment_record_mutation();
