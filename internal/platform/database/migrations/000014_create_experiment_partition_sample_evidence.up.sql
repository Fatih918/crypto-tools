CREATE TABLE cip.experiment_partition_sample_evidence (
    experiment_id UUID NOT NULL REFERENCES cip.experiments(experiment_id) ON DELETE RESTRICT,
    partition_execution_id TEXT NOT NULL
        REFERENCES cip.experiment_partition_executions(partition_execution_id) ON DELETE RESTRICT,
    backtest_run_id TEXT NOT NULL REFERENCES cip.backtest_runs(run_id) ON DELETE RESTRICT,
    partition_name TEXT NOT NULL CHECK (partition_name IN ('train', 'validation')),
    evidence_schema_version INTEGER NOT NULL CHECK (evidence_schema_version > 0),
    evidence_fingerprint CHAR(64) NOT NULL CHECK (evidence_fingerprint ~ '^[0-9a-f]{64}$'),
    result_fingerprint CHAR(64) NOT NULL CHECK (result_fingerprint ~ '^[0-9a-f]{64}$'),
    sample_count INTEGER NOT NULL CHECK (sample_count BETWEEN 1 AND 100000),
    evidence_payload JSONB NOT NULL CHECK (jsonb_typeof(evidence_payload) = 'object'),
    created_at TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (experiment_id, partition_execution_id),
    UNIQUE (experiment_id, evidence_fingerprint)
);

CREATE INDEX experiment_partition_sample_evidence_run
    ON cip.experiment_partition_sample_evidence(backtest_run_id);

CREATE TRIGGER experiment_partition_sample_evidence_immutable
BEFORE UPDATE OR DELETE ON cip.experiment_partition_sample_evidence
FOR EACH ROW EXECUTE FUNCTION cip.reject_experiment_record_mutation();
