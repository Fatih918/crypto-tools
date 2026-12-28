ALTER TABLE cip.experiment_validation_evaluation_attempts
    ADD COLUMN job_id UUID REFERENCES cip.compute_jobs(id) ON DELETE RESTRICT;

CREATE UNIQUE INDEX experiment_validation_attempts_job
    ON cip.experiment_validation_evaluation_attempts(job_id)
    WHERE job_id IS NOT NULL;
