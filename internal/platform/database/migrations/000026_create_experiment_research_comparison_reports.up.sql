CREATE TABLE cip.experiment_research_comparison_reports (
    experiment_id UUID NOT NULL
        REFERENCES cip.experiments(experiment_id) ON DELETE RESTRICT,
    cohort_fingerprint CHAR(64) NOT NULL
        CHECK (cohort_fingerprint ~ '^[0-9a-f]{64}$'),
    identity_fingerprint CHAR(64) NOT NULL
        CHECK (identity_fingerprint ~ '^[0-9a-f]{64}$'),
    artifact_schema_version INTEGER NOT NULL CHECK (artifact_schema_version > 0),
    metrics_policy_version INTEGER NOT NULL CHECK (metrics_policy_version > 0),
    source_count INTEGER NOT NULL CHECK (source_count BETWEEN 2 AND 10000),
    artifact_fingerprint CHAR(64) NOT NULL
        CHECK (artifact_fingerprint ~ '^[0-9a-f]{64}$'),
    artifact_payload JSONB NOT NULL
        CHECK (jsonb_typeof(artifact_payload) = 'object'),
    artifact_sha256 CHAR(64) NOT NULL
        CHECK (artifact_sha256 ~ '^[0-9a-f]{64}$'),
    created_at TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (experiment_id, cohort_fingerprint)
);

CREATE INDEX experiment_research_comparison_reports_created
    ON cip.experiment_research_comparison_reports(experiment_id, created_at DESC);

CREATE TRIGGER experiment_research_comparison_reports_immutable
BEFORE UPDATE OR DELETE ON cip.experiment_research_comparison_reports
FOR EACH ROW EXECUTE FUNCTION cip.reject_experiment_record_mutation();
