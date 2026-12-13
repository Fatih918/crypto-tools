CREATE TABLE cip.experiments (
    experiment_id UUID PRIMARY KEY,
    experiment_schema_version INTEGER NOT NULL CHECK (experiment_schema_version > 0),
    fingerprint CHAR(64) NOT NULL UNIQUE CHECK (fingerprint ~ '^[0-9a-f]{64}$'),
    strategy_id TEXT NOT NULL CHECK (length(btrim(strategy_id)) > 0),
    strategy_version INTEGER NOT NULL CHECK (strategy_version > 0),
    implementation_id TEXT NOT NULL CHECK (length(btrim(implementation_id)) > 0),
    dataset_fingerprint CHAR(64) NOT NULL CHECK (dataset_fingerprint ~ '^[0-9a-f]{64}$'),
    dataset_candle_count BIGINT NOT NULL CHECK (dataset_candle_count > 0),
    trial_count INTEGER NOT NULL CHECK (trial_count BETWEEN 1 AND 256),
    resource_limits JSONB NOT NULL CHECK (jsonb_typeof(resource_limits) = 'object'),
    plan_payload JSONB NOT NULL CHECK (jsonb_typeof(plan_payload) = 'object'),
    created_at TIMESTAMPTZ NOT NULL
);

CREATE INDEX experiments_created_order ON cip.experiments(created_at DESC, experiment_id);

CREATE TABLE cip.experiment_trials (
    trial_id TEXT PRIMARY KEY CHECK (length(btrim(trial_id)) > 0),
    experiment_id UUID NOT NULL REFERENCES cip.experiments(experiment_id) ON DELETE RESTRICT,
    ordinal INTEGER NOT NULL CHECK (ordinal >= 0),
    parameters JSONB NOT NULL CHECK (jsonb_typeof(parameters) = 'object'),
    parameter_fingerprint CHAR(64) NOT NULL CHECK (parameter_fingerprint ~ '^[0-9a-f]{64}$'),
    backtest_input_fingerprint CHAR(64) NOT NULL CHECK (backtest_input_fingerprint ~ '^[0-9a-f]{64}$'),
    created_at TIMESTAMPTZ NOT NULL,
    UNIQUE (experiment_id, ordinal),
    UNIQUE (experiment_id, parameter_fingerprint)
);

CREATE INDEX experiment_trials_order ON cip.experiment_trials(experiment_id, ordinal);

-- Lifecycle events are the append-only source of truth for trial state and attempts.
CREATE TABLE cip.experiment_trial_events (
    event_id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    trial_id TEXT NOT NULL REFERENCES cip.experiment_trials(trial_id) ON DELETE RESTRICT,
    attempt_number INTEGER NOT NULL CHECK (attempt_number >= 0),
    event_type TEXT NOT NULL CHECK (event_type IN ('queued', 'running', 'succeeded', 'failed', 'rejected', 'cancelled')),
    occurred_at TIMESTAMPTZ NOT NULL,
    error_code TEXT,
    backtest_run_id TEXT REFERENCES cip.backtest_runs(run_id) ON DELETE RESTRICT,
    result_fingerprint CHAR(64) CHECK (result_fingerprint IS NULL OR result_fingerprint ~ '^[0-9a-f]{64}$'),
    CHECK ((event_type IN ('failed', 'rejected') AND error_code IS NOT NULL) OR (event_type NOT IN ('failed', 'rejected') AND error_code IS NULL)),
    CHECK ((event_type = 'succeeded' AND result_fingerprint IS NOT NULL) OR (event_type <> 'succeeded' AND result_fingerprint IS NULL)),
    CHECK (event_type <> 'queued' OR attempt_number = 0),
    CHECK (event_type <> 'running' OR attempt_number > 0)
);

CREATE INDEX experiment_trial_events_order ON cip.experiment_trial_events(trial_id, event_id);
CREATE INDEX experiment_trial_events_backtest_run ON cip.experiment_trial_events(backtest_run_id) WHERE backtest_run_id IS NOT NULL;

CREATE FUNCTION cip.reject_experiment_record_mutation()
RETURNS TRIGGER
LANGUAGE plpgsql
AS $$
BEGIN
    RAISE EXCEPTION 'experiment definitions, trials, and events are immutable';
END;
$$;

CREATE TRIGGER experiments_immutable
BEFORE UPDATE OR DELETE ON cip.experiments
FOR EACH ROW EXECUTE FUNCTION cip.reject_experiment_record_mutation();
CREATE TRIGGER experiment_trials_immutable
BEFORE UPDATE OR DELETE ON cip.experiment_trials
FOR EACH ROW EXECUTE FUNCTION cip.reject_experiment_record_mutation();
CREATE TRIGGER experiment_trial_events_append_only
BEFORE UPDATE OR DELETE ON cip.experiment_trial_events
FOR EACH ROW EXECUTE FUNCTION cip.reject_experiment_record_mutation();
