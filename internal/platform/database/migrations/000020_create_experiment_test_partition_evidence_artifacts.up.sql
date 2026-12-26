CREATE TABLE cip.experiment_test_partition_evidence_artifacts (
    test_partition_execution_id TEXT PRIMARY KEY
        REFERENCES cip.experiment_test_partition_executions(test_partition_execution_id) ON DELETE RESTRICT,
    experiment_id UUID NOT NULL REFERENCES cip.experiments(experiment_id) ON DELETE RESTRICT,
    backtest_run_id TEXT NOT NULL REFERENCES cip.backtest_run_results(run_id) ON DELETE RESTRICT,
    artifact_fingerprint CHAR(64) NOT NULL CHECK (artifact_fingerprint ~ '^[0-9a-f]{64}$'),
    input_fingerprint CHAR(64) NOT NULL CHECK (input_fingerprint ~ '^[0-9a-f]{64}$'),
    result_fingerprint CHAR(64) NOT NULL CHECK (result_fingerprint ~ '^[0-9a-f]{64}$'),
    evidence_schema_version INTEGER NOT NULL CHECK (evidence_schema_version > 0),
    evidence_payload JSONB NOT NULL CHECK (jsonb_typeof(evidence_payload) = 'object'),
    evidence_sha256 CHAR(64) NOT NULL CHECK (evidence_sha256 ~ '^[0-9a-f]{64}$'),
    created_at TIMESTAMPTZ NOT NULL,
    UNIQUE (experiment_id, backtest_run_id)
);

CREATE INDEX experiment_test_partition_evidence_experiment
    ON cip.experiment_test_partition_evidence_artifacts(experiment_id, created_at DESC);

CREATE TRIGGER experiment_test_partition_evidence_artifacts_append_only
BEFORE UPDATE OR DELETE ON cip.experiment_test_partition_evidence_artifacts
FOR EACH ROW EXECUTE FUNCTION cip.reject_experiment_record_mutation();
