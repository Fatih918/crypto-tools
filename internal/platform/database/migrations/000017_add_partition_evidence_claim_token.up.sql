ALTER TABLE cip.experiment_partition_evidence_assembly_outbox
    ADD COLUMN claim_token TEXT;

ALTER TABLE cip.experiment_partition_evidence_assembly_outbox
    ADD CONSTRAINT experiment_partition_evidence_claim_token_state_check
    CHECK (
        (status = 'processing' AND claim_token IS NOT NULL AND length(claim_token) = 36)
        OR (status <> 'processing' AND claim_token IS NULL)
    );
