-- Persist a complete, versioned risk-evaluation snapshot for historical explanation.
CREATE TABLE cip.risk_assessments (
    id UUID PRIMARY KEY,
    asset_id UUID NOT NULL REFERENCES cip.assets(id) ON DELETE RESTRICT,
    policy_version TEXT NOT NULL CHECK (length(btrim(policy_version)) > 0),
    snapshot_schema_version INTEGER NOT NULL CHECK (snapshot_schema_version > 0),
    status TEXT NOT NULL CHECK (status IN ('complete', 'partial', 'insufficient_data')),
    generated_at TIMESTAMPTZ NOT NULL,
    overall_coverage_bps INTEGER NOT NULL CHECK (overall_coverage_bps BETWEEN 0 AND 10000),
    score_bps INTEGER CHECK (score_bps IS NULL OR score_bps BETWEEN 0 AND 10000),
    snapshot JSONB NOT NULL CHECK (jsonb_typeof(snapshot) = 'object'),
    snapshot_sha256 BYTEA NOT NULL CHECK (octet_length(snapshot_sha256) = 32),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX risk_assessments_asset_history
    ON cip.risk_assessments (asset_id, generated_at DESC, id DESC);
CREATE INDEX risk_assessments_policy_version
    ON cip.risk_assessments (policy_version, generated_at DESC);

CREATE FUNCTION cip.reject_risk_assessment_mutation()
RETURNS TRIGGER
LANGUAGE plpgsql
AS $$
BEGIN
    RAISE EXCEPTION 'risk assessment snapshots are append-only';
END;
$$;

CREATE TRIGGER risk_assessments_append_only
BEFORE UPDATE OR DELETE ON cip.risk_assessments
FOR EACH ROW EXECUTE FUNCTION cip.reject_risk_assessment_mutation();
