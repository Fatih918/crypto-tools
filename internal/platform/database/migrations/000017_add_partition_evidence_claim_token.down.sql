ALTER TABLE cip.experiment_partition_evidence_assembly_outbox
    DROP CONSTRAINT IF EXISTS experiment_partition_evidence_claim_token_state_check;
ALTER TABLE cip.experiment_partition_evidence_assembly_outbox
    DROP COLUMN IF EXISTS claim_token;
