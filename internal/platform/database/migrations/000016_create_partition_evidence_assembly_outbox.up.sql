ALTER TABLE cip.experiment_partition_executions
    ADD CONSTRAINT experiment_partition_executions_experiment_id_pair_unique
    UNIQUE (experiment_id, partition_execution_id);

CREATE TABLE cip.experiment_partition_evidence_assembly_outbox (
    experiment_id UUID NOT NULL,
    partition_execution_id TEXT NOT NULL,
    status TEXT NOT NULL DEFAULT 'pending'
        CHECK (status IN ('pending', 'processing', 'completed', 'failed')),
    attempts INTEGER NOT NULL DEFAULT 0 CHECK (attempts >= 0),
    available_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    locked_at TIMESTAMPTZ,
    last_error TEXT,
    created_at TIMESTAMPTZ NOT NULL,
    completed_at TIMESTAMPTZ,
    PRIMARY KEY (experiment_id, partition_execution_id),
    FOREIGN KEY (experiment_id, partition_execution_id)
        REFERENCES cip.experiment_partition_executions (experiment_id, partition_execution_id)
        ON DELETE RESTRICT,
    CHECK (
        (status = 'completed' AND completed_at IS NOT NULL AND locked_at IS NULL)
        OR (status = 'processing' AND locked_at IS NOT NULL AND completed_at IS NULL)
        OR (status IN ('pending', 'failed') AND locked_at IS NULL AND completed_at IS NULL)
    )
);

CREATE INDEX experiment_partition_evidence_assembly_pending_idx
    ON cip.experiment_partition_evidence_assembly_outbox (available_at, created_at)
    WHERE status IN ('pending', 'failed');
