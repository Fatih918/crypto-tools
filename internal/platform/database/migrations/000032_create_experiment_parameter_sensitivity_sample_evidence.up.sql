CREATE TABLE cip.experiment_parameter_sensitivity_sample_evidence (
    experiment_id UUID NOT NULL,
    sensitivity_fingerprint CHAR(64) NOT NULL CHECK (sensitivity_fingerprint ~ '^[0-9a-f]{64}$'),
    candidate_id TEXT NOT NULL,
    execution_id TEXT NOT NULL,
    backtest_run_id TEXT NOT NULL REFERENCES cip.backtest_runs(run_id) ON DELETE RESTRICT,
    input_fingerprint CHAR(64) NOT NULL CHECK (input_fingerprint ~ '^[0-9a-f]{64}$'),
    result_fingerprint CHAR(64) NOT NULL CHECK (result_fingerprint ~ '^[0-9a-f]{64}$'),
    evidence_fingerprint CHAR(64) NOT NULL CHECK (evidence_fingerprint ~ '^[0-9a-f]{64}$'),
    evidence_schema_version INTEGER NOT NULL CHECK (evidence_schema_version = 1),
    sample_count INTEGER NOT NULL CHECK (sample_count BETWEEN 0 AND 100000),
    evidence_payload JSONB NOT NULL CHECK (jsonb_typeof(evidence_payload) = 'object'),
    evidence_sha256 CHAR(64) NOT NULL CHECK (evidence_sha256 ~ '^[0-9a-f]{64}$'),
    created_at TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (experiment_id, sensitivity_fingerprint, candidate_id),
    UNIQUE (experiment_id, evidence_fingerprint),
    FOREIGN KEY (experiment_id, sensitivity_fingerprint, candidate_id, execution_id)
      REFERENCES cip.experiment_parameter_sensitivity_execution_manifests
      (experiment_id, sensitivity_fingerprint, candidate_id, execution_id) ON DELETE RESTRICT
);
CREATE INDEX experiment_parameter_sensitivity_sample_evidence_run
  ON cip.experiment_parameter_sensitivity_sample_evidence(backtest_run_id);
CREATE TRIGGER experiment_parameter_sensitivity_sample_evidence_immutable
BEFORE UPDATE OR DELETE ON cip.experiment_parameter_sensitivity_sample_evidence
FOR EACH ROW EXECUTE FUNCTION cip.reject_experiment_record_mutation();
