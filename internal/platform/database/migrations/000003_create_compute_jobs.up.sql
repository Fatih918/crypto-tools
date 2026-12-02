CREATE TABLE cip.compute_jobs (
    id UUID PRIMARY KEY,
    job_type TEXT NOT NULL CHECK (job_type ~ '^[a-z][a-z0-9_.-]{1,127}
    schema_version TEXT NOT NULL CHECK (length(btrim(schema_version)) > 0),
    payload JSONB NOT NULL CHECK (jsonb_typeof(payload) = 'object'),
    status TEXT NOT NULL DEFAULT 'queued'
        CHECK (status IN ('queued', 'running', 'succeeded', 'failed', 'cancelled')),
    priority SMALLINT NOT NULL DEFAULT 0,
    attempts INTEGER NOT NULL DEFAULT 0 CHECK (attempts >= 0),
    max_attempts INTEGER NOT NULL DEFAULT 3 CHECK (max_attempts >= 1 AND attempts <= max_attempts),
    available_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    lease_owner TEXT,
    lease_expires_at TIMESTAMPTZ,
    heartbeat_at TIMESTAMPTZ,
    correlation_id UUID NOT NULL,
    idempotency_key TEXT,
    result JSONB CHECK (result IS NULL OR jsonb_typeof(result) = 'object'),
    error JSONB CHECK (error IS NULL OR jsonb_typeof(error) = 'object'),
    cancel_requested_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    started_at TIMESTAMPTZ,
    completed_at TIMESTAMPTZ,
    CHECK (
        (status = 'running' AND lease_owner IS NOT NULL AND lease_expires_at IS NOT NULL)
        OR
        (status <> 'running' AND lease_owner IS NULL AND lease_expires_at IS NULL)
    ),
    CHECK (
        (status IN ('succeeded', 'failed', 'cancelled') AND completed_at IS NOT NULL)
        OR
        (status NOT IN ('succeeded', 'failed', 'cancelled') AND completed_at IS NULL)
    )
);
CREATE UNIQUE INDEX compute_jobs_idempotency
    ON cip.compute_jobs (job_type, idempotency_key)
    WHERE idempotency_key IS NOT NULL;
CREATE INDEX compute_jobs_claim_queue
    ON cip.compute_jobs (priority DESC, available_at, created_at)
    WHERE status = 'queued';
CREATE INDEX compute_jobs_expired_leases
    ON cip.compute_jobs (lease_expires_at)
    WHERE status = 'running';
CREATE INDEX compute_jobs_correlation
    ON cip.compute_jobs (correlation_id);
),
    schema_version TEXT NOT NULL CHECK (length(btrim(schema_version)) > 0),
    payload JSONB NOT NULL CHECK (jsonb_typeof(payload) = 'object'),
    status TEXT NOT NULL DEFAULT 'queued'
        CHECK (status IN ('queued', 'running', 'succeeded', 'failed', 'cancelled')),
    priority SMALLINT NOT NULL DEFAULT 0,
    attempts INTEGER NOT NULL DEFAULT 0 CHECK (attempts >= 0),
    max_attempts INTEGER NOT NULL DEFAULT 3 CHECK (max_attempts >= 1 AND attempts <= max_attempts),
    available_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    lease_owner TEXT,
    lease_expires_at TIMESTAMPTZ,
    heartbeat_at TIMESTAMPTZ,
    correlation_id UUID NOT NULL,
    idempotency_key TEXT,
    result JSONB CHECK (result IS NULL OR jsonb_typeof(result) = 'object'),
    error JSONB CHECK (error IS NULL OR jsonb_typeof(error) = 'object'),
    cancel_requested_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    started_at TIMESTAMPTZ,
    completed_at TIMESTAMPTZ,
    CHECK (
        (status = 'running' AND lease_owner IS NOT NULL AND lease_expires_at IS NOT NULL)
        OR
        (status <> 'running' AND lease_owner IS NULL AND lease_expires_at IS NULL)
    ),
    CHECK (
        (status IN ('succeeded', 'failed', 'cancelled') AND completed_at IS NOT NULL)
        OR
        (status NOT IN ('succeeded', 'failed', 'cancelled') AND completed_at IS NULL)
    )
);
CREATE UNIQUE INDEX compute_jobs_idempotency
    ON cip.compute_jobs (job_type, idempotency_key)
    WHERE idempotency_key IS NOT NULL;
CREATE INDEX compute_jobs_claim_queue
    ON cip.compute_jobs (priority DESC, available_at, created_at)
    WHERE status = 'queued';
CREATE INDEX compute_jobs_expired_leases
    ON cip.compute_jobs (lease_expires_at)
    WHERE status = 'running';
CREATE INDEX compute_jobs_correlation
    ON cip.compute_jobs (correlation_id);
