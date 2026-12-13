package database

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Fatih918/crypto-tools/internal/experiment"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

var (
	ErrExperimentNotFound            = errors.New("experiment not found")
	ErrExperimentConflict            = errors.New("experiment already exists")
	ErrExperimentIdempotencyConflict = errors.New("experiment idempotency key was reused with different input")
	ErrExperimentTrialNotFound       = errors.New("experiment trial not found")
	ErrInvalidExperimentRecord       = errors.New("invalid experiment record")
)

type experimentDB interface {
	Begin(context.Context) (pgx.Tx, error)
	QueryRow(context.Context, string, ...any) pgx.Row
}

type ExperimentRepository struct{ db experimentDB }

func NewExperimentRepository(db experimentDB) (*ExperimentRepository, error) {
	if db == nil {
		return nil, errors.New("PostgreSQL database is required")
	}
	return &ExperimentRepository{db: db}, nil
}

// Create persists the immutable plan, every enumerated trial, and each initial
// queued event in one transaction. It never executes a trial.
func (r *ExperimentRepository) Create(ctx context.Context, experimentID string, plan experiment.Plan, createdAt time.Time) error {
	if r == nil || r.db == nil {
		return errors.New("experiment repository is not initialized")
	}
	tx, err := r.db.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin experiment creation: %w", err)
	}
	defer tx.Rollback(ctx)
	if err := r.CreateInTx(ctx, tx, experimentID, plan, createdAt); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit experiment creation: %w", err)
	}
	return nil
}

// CreateInTx persists an immutable plan and all trials using the caller's transaction.
func (r *ExperimentRepository) CreateInTx(ctx context.Context, tx pgx.Tx, experimentID string, plan experiment.Plan, createdAt time.Time) error {
	if r == nil || r.db == nil || tx == nil {
		return errors.New("experiment repository and transaction are required")
	}
	if strings.TrimSpace(experimentID) != experimentID || experimentID == "" || createdAt.IsZero() || createdAt.Location() != time.UTC {
		return fmt.Errorf("%w: canonical UUID and explicit UTC creation time are required", ErrInvalidExperimentRecord)
	}
	if plan.SchemaVersion != experiment.ExperimentSchemaVersion || len(plan.Fingerprint) != 64 ||
		plan.TrialCount <= 0 || plan.TrialCount != len(plan.Trials) || plan.TrialCount > experiment.HardMaxTrials ||
		plan.DatasetCandleCount <= 0 || plan.DatasetFingerprint == "" || plan.Strategy.ID == "" ||
		plan.Strategy.Version <= 0 || plan.ImplementationID == "" {
		return fmt.Errorf("%w: plan metadata is incomplete or inconsistent", ErrInvalidExperimentRecord)
	}
	if err := plan.Limits.Validate(); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidExperimentRecord, err)
	}
	payload, err := json.Marshal(plan)
	if err != nil {
		return fmt.Errorf("serialize experiment plan: %w", err)
	}
	limits, err := json.Marshal(plan.Limits)
	if err != nil {
		return fmt.Errorf("serialize experiment limits: %w", err)
	}
	_, err = tx.Exec(ctx, `INSERT INTO cip.experiments
        (experiment_id, experiment_schema_version, fingerprint, strategy_id, strategy_version,
         implementation_id, dataset_fingerprint, dataset_candle_count, trial_count, resource_limits, plan_payload, created_at)
        VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10::jsonb, $11::jsonb, $12)`,
		experimentID, plan.SchemaVersion, plan.Fingerprint, plan.Strategy.ID, plan.Strategy.Version,
		plan.ImplementationID, plan.DatasetFingerprint, plan.DatasetCandleCount, plan.TrialCount,
		string(limits), string(payload), createdAt)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return fmt.Errorf("%w: %s", ErrExperimentConflict, experimentID)
		}
		return fmt.Errorf("insert experiment definition: %w", err)
	}
	for _, trial := range plan.Trials {
		if trial.ID == "" || trial.Ordinal < 0 || len(trial.ParameterFingerprint) != 64 ||
			len(trial.BacktestInputFingerprint) != 64 || !json.Valid(trial.Parameters) {
			return fmt.Errorf("%w: trial %d is incomplete", ErrInvalidExperimentRecord, trial.Ordinal)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO cip.experiment_trials
            (trial_id, experiment_id, ordinal, parameters, parameter_fingerprint, backtest_input_fingerprint, created_at)
            VALUES ($1, $2, $3, $4::jsonb, $5, $6, $7)`,
			trial.ID, experimentID, trial.Ordinal, string(trial.Parameters), trial.ParameterFingerprint,
			trial.BacktestInputFingerprint, createdAt); err != nil {
			return fmt.Errorf("insert experiment trial %q: %w", trial.ID, err)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO cip.experiment_trial_events
            (trial_id, attempt_number, event_type, occurred_at) VALUES ($1, 0, 'queued', $2)`, trial.ID, createdAt); err != nil {
			return fmt.Errorf("insert initial trial event %q: %w", trial.ID, err)
		}
	}
	return nil
}

// CreateIdempotent atomically binds a caller idempotency key to an immutable plan.
// Repeating the same key and fingerprint returns the original experiment; reusing
// the key for different input is rejected.
func (r *ExperimentRepository) CreateIdempotent(ctx context.Context, experimentID, idempotencyKey string, plan experiment.Plan, createdAt time.Time) (string, bool, error) {
	if r == nil || r.db == nil {
		return "", false, errors.New("experiment repository is not initialized")
	}
	tx, err := r.db.Begin(ctx)
	if err != nil {
		return "", false, fmt.Errorf("begin idempotent experiment submission: %w", err)
	}
	defer tx.Rollback(ctx)
	existingID, created, err := r.CreateIdempotentInTx(ctx, tx, experimentID, idempotencyKey, plan, createdAt)
	if err != nil {
		return "", false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return "", false, fmt.Errorf("commit idempotent experiment submission: %w", err)
	}
	return existingID, created, nil
}

// CreateIdempotentInTx binds a caller key to an immutable plan using the caller's
// transaction. It permits the application layer to atomically include queue jobs.
func (r *ExperimentRepository) CreateIdempotentInTx(ctx context.Context, tx pgx.Tx, experimentID, idempotencyKey string, plan experiment.Plan, createdAt time.Time) (string, bool, error) {
	if r == nil || r.db == nil || tx == nil {
		return "", false, errors.New("experiment repository and transaction are required")
	}
	if strings.TrimSpace(idempotencyKey) != idempotencyKey || len(idempotencyKey) < 1 || len(idempotencyKey) > 200 {
		return "", false, fmt.Errorf("%w: idempotency key must contain 1 to 200 characters without edge whitespace", ErrInvalidExperimentRecord)
	}
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1, 0))", idempotencyKey); err != nil {
		return "", false, fmt.Errorf("lock experiment idempotency key: %w", err)
	}
	var existingID, existingFingerprint string
	err := tx.QueryRow(ctx, `SELECT experiment_id::text, fingerprint
        FROM cip.experiment_submission_keys WHERE idempotency_key=$1`, idempotencyKey).Scan(&existingID, &existingFingerprint)
	if err == nil {
		if existingFingerprint != plan.Fingerprint {
			return "", false, ErrExperimentIdempotencyConflict
		}
		return existingID, false, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return "", false, fmt.Errorf("lookup experiment idempotency key: %w", err)
	}
	if err := r.CreateInTx(ctx, tx, experimentID, plan, createdAt); err != nil {
		return "", false, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO cip.experiment_submission_keys
        (idempotency_key, experiment_id, fingerprint, created_at) VALUES ($1, $2, $3, $4)`,
		idempotencyKey, experimentID, plan.Fingerprint, createdAt); err != nil {
		return "", false, fmt.Errorf("persist experiment idempotency key: %w", err)
	}
	return experimentID, true, nil
}

// Get returns the bounded, immutable plan payload. Trial count is capped by M14.4.1.
func (r *ExperimentRepository) Get(ctx context.Context, experimentID string) (experiment.Plan, error) {
	if r == nil || r.db == nil {
		return experiment.Plan{}, errors.New("experiment repository is not initialized")
	}
	var payload string
	if err := r.db.QueryRow(ctx, "SELECT plan_payload::text FROM cip.experiments WHERE experiment_id = $1", experimentID).Scan(&payload); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return experiment.Plan{}, ErrExperimentNotFound
		}
		return experiment.Plan{}, fmt.Errorf("read experiment plan: %w", err)
	}
	var plan experiment.Plan
	if err := json.Unmarshal([]byte(payload), &plan); err != nil {
		return experiment.Plan{}, fmt.Errorf("decode experiment plan: %w", err)
	}
	if plan.TrialCount != len(plan.Trials) || plan.TrialCount > experiment.HardMaxTrials {
		return experiment.Plan{}, fmt.Errorf("%w: persisted plan trial count is inconsistent", ErrInvalidExperimentRecord)
	}
	return plan, nil
}


// GetInTx returns the immutable plan using the caller's transaction.
func (r *ExperimentRepository) GetInTx(ctx context.Context, tx pgx.Tx, experimentID string) (experiment.Plan, error) {
	if r == nil || r.db == nil || tx == nil {
		return experiment.Plan{}, errors.New("experiment repository and transaction are required")
	}
	var payload string
	if err := tx.QueryRow(ctx, "SELECT plan_payload::text FROM cip.experiments WHERE experiment_id = $1", experimentID).Scan(&payload); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return experiment.Plan{}, ErrExperimentNotFound
		}
		return experiment.Plan{}, fmt.Errorf("read experiment plan in transaction: %w", err)
	}
	var plan experiment.Plan
	if err := json.Unmarshal([]byte(payload), &plan); err != nil {
		return experiment.Plan{}, fmt.Errorf("decode experiment plan: %w", err)
	}
	if plan.TrialCount != len(plan.Trials) || plan.TrialCount > experiment.HardMaxTrials {
		return experiment.Plan{}, fmt.Errorf("%w: persisted plan trial count is inconsistent", ErrInvalidExperimentRecord)
	}
	return plan, nil
}

// AppendEvent appends one legal lifecycle event. A failed attempt may be retried
// with the next attempt number; successful/rejected/cancelled trials are terminal.
func (r *ExperimentRepository) AppendEvent(ctx context.Context, trialID, eventType string, attemptNumber int, occurredAt time.Time, errorCode, backtestRunID, resultFingerprint string) error {
	if r == nil || r.db == nil {
		return errors.New("experiment repository is not initialized")
	}
	if strings.TrimSpace(trialID) != trialID || trialID == "" || occurredAt.IsZero() || occurredAt.Location() != time.UTC {
		return fmt.Errorf("%w: canonical trial ID and explicit UTC timestamp are required", ErrInvalidExperimentRecord)
	}
	tx, err := r.db.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin trial event append: %w", err)
	}
	defer tx.Rollback(ctx)

	var exists bool
	if err := tx.QueryRow(ctx, "SELECT TRUE FROM cip.experiment_trials WHERE trial_id = $1 FOR UPDATE", trialID).Scan(&exists); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrExperimentTrialNotFound
		}
		return fmt.Errorf("lock experiment trial: %w", err)
	}
	var current string
	var previousAttempt int
	var previousAt time.Time
	if err := tx.QueryRow(ctx, `SELECT event_type, attempt_number, occurred_at FROM cip.experiment_trial_events
        WHERE trial_id = $1 ORDER BY event_id DESC LIMIT 1`, trialID).Scan(&current, &previousAttempt, &previousAt); err != nil {
		return fmt.Errorf("read latest trial event: %w", err)
	}
	if occurredAt.Before(previousAt.UTC()) {
		return fmt.Errorf("%w: event timestamp precedes prior event", ErrInvalidExperimentRecord)
	}
	valid := false
	switch current {
	case "queued":
		valid = (eventType == "running" && attemptNumber == 1) || (eventType == "rejected" && attemptNumber == 0) || (eventType == "cancelled" && attemptNumber == 0)
	case "failed":
		valid = eventType == "running" && attemptNumber == previousAttempt+1
	case "running":
		valid = (eventType == "succeeded" || eventType == "failed" || eventType == "cancelled") && attemptNumber == previousAttempt
	}
	if !valid {
		return fmt.Errorf("%w: illegal trial transition %s -> %s at attempt %d", ErrInvalidExperimentRecord, current, eventType, attemptNumber)
	}
	if (eventType == "failed" || eventType == "rejected") != (errorCode != "") {
		return fmt.Errorf("%w: failed/rejected events require an error code only", ErrInvalidExperimentRecord)
	}
	if (eventType == "succeeded") != (resultFingerprint != "") {
		return fmt.Errorf("%w: succeeded events require a result fingerprint only", ErrInvalidExperimentRecord)
	}
	if eventType != "succeeded" && resultFingerprint != "" {
		return fmt.Errorf("%w: result fingerprint is only valid for success", ErrInvalidExperimentRecord)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO cip.experiment_trial_events
        (trial_id, attempt_number, event_type, occurred_at, error_code, backtest_run_id, result_fingerprint)
        VALUES ($1, $2, $3, $4, NULLIF($5, ''), NULLIF($6, ''), NULLIF($7, ''))`,
		trialID, attemptNumber, eventType, occurredAt, errorCode, backtestRunID, resultFingerprint); err != nil {
		return fmt.Errorf("append trial lifecycle event: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit trial event: %w", err)
	}
	return nil
}
