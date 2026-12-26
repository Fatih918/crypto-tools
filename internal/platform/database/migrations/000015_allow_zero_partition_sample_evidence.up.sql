ALTER TABLE cip.experiment_partition_sample_evidence
    DROP CONSTRAINT experiment_partition_sample_evidence_sample_count_check;

ALTER TABLE cip.experiment_partition_sample_evidence
    ADD CONSTRAINT experiment_partition_sample_evidence_sample_count_check
    CHECK (sample_count BETWEEN 0 AND 100000);
