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
