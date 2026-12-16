package database

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"time"

	"github.com/Fatih918/crypto-tools/internal/experiment"
	"github.com/jackc/pgx/v5"
)

var (
	ErrTestPartitionExecutionNotFound = errors.New("experiment test partition execution not found")
	ErrTestPartitionExecutionConflict = errors.New("test partition execution conflicts with persisted record")
)

type ExperimentTestPartitionExecutionRepository struct{ db experimentDB }

func NewExperimentTestPartitionExecutionRepository(db experimentDB) (*ExperimentTestPartitionExecutionRepository, error) {
	if db == nil {
		return nil, errors.New("PostgreSQL database is required")
	}
	return &ExperimentTestPartitionExecutionRepository{db: db}, nil
}

// Store persists one immutable final-test identity. The repository independently
// reloads and verifies the frozen selection artifact; callers cannot persist an
// execution derived from an unpersisted or different in-memory artifact.
func (r *ExperimentTestPartitionExecutionRepository) Store(
	ctx context.Context,
	experimentID string,
	execution experiment.TestPartitionExecution,
	createdAt time.Time,
) (bool, error) {
	if r == nil || r.db == nil {
		return false, errors.New("test partition execution repository is not initialized")
	}
	if strings.TrimSpace(experimentID) != experimentID || experimentID == "" ||
		createdAt.IsZero() || createdAt.Location() != time.UTC {
		return false, fmt.Errorf("%w: canonical experiment ID and explicit UTC timestamp are required", ErrInvalidExperimentRecord)
	}
	tx, err := r.db.Begin(ctx)
	if err != nil {
		return false, fmt.Errorf("begin test partition execution persistence: %w", err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()

	plan, artifact, err := loadFrozenSelectionForTestExecution(ctx, tx, experimentID, execution.SelectionArtifactFingerprint)
	if err != nil {
		return false, err
	}
	expected, _, err := experiment.BuildTestPartitionExecution(plan, artifact)
	if err != nil || !reflect.DeepEqual(expected, execution) {
		return false, fmt.Errorf("%w: supplied test execution differs from frozen selection-derived identity", ErrInvalidExperimentRecord)
	}
	payload, err := json.Marshal(execution)
	if err != nil {
		return false, fmt.Errorf("encode immutable test partition execution: %w", err)
	}
	tag, err := tx.Exec(ctx, `INSERT INTO cip.experiment_test_partition_executions
		(test_partition_execution_id, experiment_id, artifact_fingerprint, selected_trial_id,
		 plan_fingerprint, dataset_fingerprint, split_fingerprint, input_fingerprint,
		 range_start, range_end, candle_count, execution_payload, created_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12::jsonb,$13)
		ON CONFLICT DO NOTHING`,
		execution.ID, experimentID, execution.SelectionArtifactFingerprint, execution.SelectedTrialID,
		execution.PlanFingerprint, execution.DatasetFingerprint, execution.SplitFingerprint,
		execution.InputFingerprint, execution.Range.Start, execution.Range.End,
		execution.CandleCount, string(payload), createdAt)
	if err != nil {
		return false, fmt.Errorf("insert immutable test partition execution: %w", err)
	}
	if tag.RowsAffected() == 1 {
		if _, err := tx.Exec(ctx, `INSERT INTO cip.experiment_test_partition_execution_events
			(test_partition_execution_id, attempt_number, event_type, occurred_at)
			VALUES ($1, 0, 'queued', $2)`, execution.ID, createdAt); err != nil {
			return false, fmt.Errorf("append initial queued test execution event: %w", err)
		}
		if err := tx.Commit(ctx); err != nil {
			return false, fmt.Errorf("commit test partition execution: %w", err)
		}
		return true, nil
	}

	var existingPayload string
	err = tx.QueryRow(ctx, `SELECT execution_payload::text
		FROM cip.experiment_test_partition_executions
		WHERE test_partition_execution_id=$1 OR
			(experiment_id=$2 AND artifact_fingerprint=$3)
		FOR SHARE`, execution.ID, experimentID, execution.SelectionArtifactFingerprint).Scan(&existingPayload)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return false, ErrTestPartitionExecutionConflict
		}
		return false, fmt.Errorf("read existing test execution after conflict: %w", err)
	}
	var existing experiment.TestPartitionExecution
	if err := json.Unmarshal([]byte(existingPayload), &existing); err != nil {
		return false, fmt.Errorf("decode existing test execution: %w", err)
	}
	if !reflect.DeepEqual(existing, execution) {
		return false, ErrTestPartitionExecutionConflict
	}
	if err := tx.Commit(ctx); err != nil {
		return false, fmt.Errorf("commit idempotent test execution lookup: %w", err)
	}
	return false, nil
}

// Get reloads the exact frozen artifact and reconstructs the execution identity
// before returning the stored payload.
func (r *ExperimentTestPartitionExecutionRepository) Get(
	ctx context.Context,
	experimentID, executionID string,
) (experiment.TestPartitionExecution, error) {
	if r == nil || r.db == nil {
		return experiment.TestPartitionExecution{}, errors.New("test partition execution repository is not initialized")
	}
	if strings.TrimSpace(experimentID) != experimentID || experimentID == "" ||
		strings.TrimSpace(executionID) != executionID || executionID == "" {
		return experiment.TestPartitionExecution{}, fmt.Errorf("%w: experiment and execution IDs are required", ErrInvalidExperimentRecord)
	}
	tx, err := r.db.Begin(ctx)
	if err != nil {
		return experiment.TestPartitionExecution{}, fmt.Errorf("begin test execution read: %w", err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()

	var artifactFingerprint, payload string
	err = tx.QueryRow(ctx, `SELECT artifact_fingerprint, execution_payload::text
		FROM cip.experiment_test_partition_executions
		WHERE experiment_id=$1 AND test_partition_execution_id=$2`,
		experimentID, executionID).Scan(&artifactFingerprint, &payload)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return experiment.TestPartitionExecution{}, ErrTestPartitionExecutionNotFound
		}
		return experiment.TestPartitionExecution{}, fmt.Errorf("read persisted test execution: %w", err)
	}
	plan, artifact, err := loadFrozenSelectionForTestExecution(ctx, tx, experimentID, artifactFingerprint)
	if err != nil {
		return experiment.TestPartitionExecution{}, err
	}
	var stored experiment.TestPartitionExecution
	if err := json.Unmarshal([]byte(payload), &stored); err != nil {
		return experiment.TestPartitionExecution{}, fmt.Errorf("decode persisted test execution: %w", err)
	}
	expected, _, err := experiment.BuildTestPartitionExecution(plan, artifact)
	if err != nil || !reflect.DeepEqual(expected, stored) || stored.ID != executionID {
		return experiment.TestPartitionExecution{}, fmt.Errorf("%w: persisted test execution failed identity verification", ErrInvalidExperimentRecord)
	}
	if err := tx.Commit(ctx); err != nil {
		return experiment.TestPartitionExecution{}, fmt.Errorf("commit test execution read: %w", err)
	}
	return stored, nil
}

func loadFrozenSelectionForTestExecution(
	ctx context.Context,
	tx pgx.Tx,
	experimentID, artifactFingerprint string,
) (experiment.Plan, experiment.SelectionArtifact, error) {
	var planPayload, artifactPayload string
	err := tx.QueryRow(ctx, `SELECT e.plan_payload::text, a.artifact_payload::text
		FROM cip.experiments e
		JOIN cip.experiment_selection_artifacts a ON a.experiment_id=e.experiment_id
		WHERE e.experiment_id=$1 AND a.artifact_fingerprint=$2
		FOR SHARE OF e, a`, experimentID, artifactFingerprint).Scan(&planPayload, &artifactPayload)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return experiment.Plan{}, experiment.SelectionArtifact{}, ErrSelectionArtifactNotFound
		}
		return experiment.Plan{}, experiment.SelectionArtifact{}, fmt.Errorf("load persisted frozen selection artifact: %w", err)
	}
	var plan experiment.Plan
	var artifact experiment.SelectionArtifact
	if err := json.Unmarshal([]byte(planPayload), &plan); err != nil {
		return experiment.Plan{}, experiment.SelectionArtifact{}, fmt.Errorf("decode immutable experiment plan: %w", err)
	}
	if err := json.Unmarshal([]byte(artifactPayload), &artifact); err != nil {
		return experiment.Plan{}, experiment.SelectionArtifact{}, fmt.Errorf("decode frozen selection artifact: %w", err)
	}
	if err := experiment.ValidateSelectionArtifact(artifact, plan); err != nil {
		return experiment.Plan{}, experiment.SelectionArtifact{}, fmt.Errorf("verify persisted frozen selection artifact: %w", err)
	}
	// Revalidate every referenced successful M13 result in the same snapshot;
	// a valid compact envelope alone is not sufficient execution authority.
	if err := (&ExperimentSelectionRepository{}).validateEvidenceReferences(ctx, tx, artifact); err != nil {
		return experiment.Plan{}, experiment.SelectionArtifact{}, fmt.Errorf("verify frozen train/validation evidence references: %w", err)
	}
	if artifact.Fingerprint != artifactFingerprint {
		return experiment.Plan{}, experiment.SelectionArtifact{}, fmt.Errorf("%w: frozen artifact fingerprint mismatch", ErrInvalidExperimentRecord)
	}
	return plan, artifact, nil
}


// AppendEventInTx appends one test lifecycle transition while holding the
// immutable test execution row lock. Queue and M13 changes can share this tx.
func (r *ExperimentTestPartitionExecutionRepository) AppendEventInTx(
	ctx context.Context,
	tx pgx.Tx,
	experimentID, executionID string,
	next experiment.TestPartitionExecutionEvent,
) error {
	if r == nil || r.db == nil || tx == nil {
		return errors.New("test execution repository and transaction are required")
	}
	if strings.TrimSpace(experimentID) != experimentID || experimentID == "" ||
		strings.TrimSpace(executionID) != executionID || executionID == "" {
		return fmt.Errorf("%w: canonical experiment and test execution IDs are required", ErrInvalidExperimentRecord)
	}
	var persistedID string
	if err := tx.QueryRow(ctx, `SELECT test_partition_execution_id
		FROM cip.experiment_test_partition_executions
		WHERE experiment_id=$1 AND test_partition_execution_id=$2
		FOR UPDATE`, experimentID, executionID).Scan(&persistedID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrTestPartitionExecutionNotFound
		}
		return fmt.Errorf("lock test execution lifecycle: %w", err)
	}
	previous, err := r.LatestEventInTx(ctx, tx, experimentID, executionID)
	var previousPtr *experiment.TestPartitionExecutionEvent
	if err == nil {
		previousPtr = &previous
	} else if !errors.Is(err, ErrTestPartitionExecutionEventNotFound) {
		return err
	}
	if err := experiment.ValidateTestPartitionEventTransition(previousPtr, next); err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO cip.experiment_test_partition_execution_events
		(test_partition_execution_id, attempt_number, event_type, occurred_at, error_code, backtest_run_id, result_fingerprint)
		VALUES ($1,$2,$3,$4,NULLIF($5,''),NULLIF($6,''),NULLIF($7,''))`,
		executionID, next.AttemptNumber, next.Type, next.OccurredAt,
		next.ErrorCode, next.BacktestRunID, next.ResultFingerprint)
	if err != nil {
		return fmt.Errorf("append test execution lifecycle event: %w", err)
	}
	return nil
}

// LatestEventInTx returns the latest durable test lifecycle event.
func (r *ExperimentTestPartitionExecutionRepository) LatestEventInTx(
	ctx context.Context,
	tx pgx.Tx,
	experimentID, executionID string,
) (experiment.TestPartitionExecutionEvent, error) {
	if r == nil || r.db == nil || tx == nil {
		return experiment.TestPartitionExecutionEvent{}, errors.New("test execution repository and transaction are required")
	}
	var event experiment.TestPartitionExecutionEvent
	err := tx.QueryRow(ctx, `SELECT ev.attempt_number, ev.event_type, ev.occurred_at,
		COALESCE(ev.error_code,''), COALESCE(ev.backtest_run_id,''), COALESCE(ev.result_fingerprint,'')
		FROM cip.experiment_test_partition_execution_events ev
		JOIN cip.experiment_test_partition_executions p USING (test_partition_execution_id)
		WHERE p.experiment_id=$1 AND p.test_partition_execution_id=$2
		ORDER BY ev.event_id DESC LIMIT 1`, experimentID, executionID).Scan(
		&event.AttemptNumber, &event.Type, &event.OccurredAt,
		&event.ErrorCode, &event.BacktestRunID, &event.ResultFingerprint)
	if errors.Is(err, pgx.ErrNoRows) {
		return experiment.TestPartitionExecutionEvent{}, ErrTestPartitionExecutionEventNotFound
	}
	if err != nil {
		return experiment.TestPartitionExecutionEvent{}, fmt.Errorf("read latest test execution lifecycle event: %w", err)
	}
	return event, nil
}

var ErrTestPartitionExecutionEventNotFound = errors.New("test partition execution lifecycle event not found")
