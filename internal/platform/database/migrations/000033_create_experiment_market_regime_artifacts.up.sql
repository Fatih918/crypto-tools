CREATE TABLE cip.experiment_market_regime_artifacts (
    provider_id TEXT NOT NULL CHECK (length(btrim(provider_id)) > 0),
    instrument_id TEXT NOT NULL CHECK (length(btrim(instrument_id)) > 0),
    timeframe TEXT NOT NULL CHECK (length(btrim(timeframe)) > 0),
    evaluated_at TIMESTAMPTZ NOT NULL,
    policy_fingerprint CHAR(64) NOT NULL CHECK (policy_fingerprint ~ '^[0-9a-f]{64}$'),
    dataset_fingerprint CHAR(64) NOT NULL CHECK (dataset_fingerprint ~ '^[0-9a-f]{64}$'),
    artifact_fingerprint CHAR(64) NOT NULL CHECK (artifact_fingerprint ~ '^[0-9a-f]{64}$'),
    artifact_schema_version INTEGER NOT NULL CHECK (artifact_schema_version = 1),
    evidence_status TEXT NOT NULL CHECK (evidence_status IN ('sufficient', 'insufficient_evidence')),
    sample_count INTEGER NOT NULL CHECK (sample_count BETWEEN 1 AND 500),
    artifact_payload JSONB NOT NULL CHECK (jsonb_typeof(artifact_payload) = 'object'),
    artifact_sha256 CHAR(64) NOT NULL CHECK (artifact_sha256 ~ '^[0-9a-f]{64}$'),
    created_at TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (artifact_fingerprint),
    UNIQUE (provider_id, instrument_id, timeframe, evaluated_at, policy_fingerprint)
);
CREATE INDEX experiment_market_regime_artifacts_lookup
    ON cip.experiment_market_regime_artifacts(provider_id, instrument_id, timeframe, evaluated_at DESC);
CREATE TRIGGER experiment_market_regime_artifacts_immutable
BEFORE UPDATE OR DELETE ON cip.experiment_market_regime_artifacts
FOR EACH ROW EXECUTE FUNCTION cip.reject_experiment_record_mutation();
