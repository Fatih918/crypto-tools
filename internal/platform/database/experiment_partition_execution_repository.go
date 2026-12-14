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
	ErrPartitionExecutionNotFound = errors.New("experiment partition execution not found")
	ErrPartitionExecutionConflict = errors.New("partition execution identity conflicts with persisted record")
)

type ExperimentPartitionExecutionRepository struct{ db experimentDB }

func NewExperimentPartitionExecutionRepository(db experimentDB) (*ExperimentPartitionExecutionRepository, error) {
	if db == nil {
		return nil, errors.New("PostgreSQL database is required")
	}
	return &ExperimentPartitionExecutionRepository{db: db}, nil
}

// Store persists a deterministic train/validation execution identity and its
// leakage-safe split as immutable JSON. The identity is rebuilt against the
// persisted plan before any write; callers cannot persist a hand-crafted range.
func (r *ExperimentPartitionExecutionRepository) Store(
	ctx context.Context,
	experimentID string,
	execution experiment.PartitionExecution,
	split experiment.LeakageSafeSplit,
	createdAt time.Time,
) (bool, error) {
	if r == nil || r.db == nil {
		return false, errors.New("partition execution repository is not initialized")
	}
	if tx == nil {
		return false, errors.New("partition execution transaction is required")
	}
	created, err := r.StoreInTx(ctx, tx, experimentID, execution, split, createdAt)
	if err != nil {
		return false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return false, fmt.Errorf("commit partition execution: %w", err)
	}
	return created, nil
}

// StoreInTx persists an immutable partition execution within a caller-owned
// transaction. This allows partition identity and its compute-job admission to
// commit or roll back atomically.
func (r *ExperimentPartitionExecutionRepository) StoreInTx(
	ctx context.Context,
	tx pgx.Tx,
	experimentID string,
	execution experiment.PartitionExecution,
	split experiment.LeakageSafeSplit,
	createdAt time.Time,
) (bool, error) {
	if r == nil || r.db == nil {
		return false, errors.New("partition execution repository is not initialized")
	}
	if strings.TrimSpace(experimentID) != experimentID || experimentID == "" ||
		createdAt.IsZero() || createdAt.Location() != time.UTC {
		return false, fmt.Errorf("%w: canonical experiment ID and explicit UTC timestamp are required", ErrInvalidExperimentRecord)
	}
	tx, err := r.db.Begin(ctx)
	if err != nil {
		return false, fmt.Errorf("begin partition execution persistence: %w", err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()

	var planPayload string
	if err := tx.QueryRow(ctx, `SELECT plan_payload::text FROM cip.experiments
		WHERE experiment_id=$1 FOR SHARE`, experimentID).Scan(&planPayload); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return false, ErrExperimentNotFound
		}
		return false, fmt.Errorf("load immutable experiment plan: %w", err)
	}
	var plan experiment.Plan
	if err := json.Unmarshal([]byte(planPayload), &plan); err != nil {
		return false, fmt.Errorf("decode immutable experiment plan: %w", err)
	}
	expected, _, err := experiment.BuildPartitionExecution(plan, execution.TrialID, split, execution.Partition)
	if err != nil {
		return false, fmt.Errorf("rebuild partition execution identity: %w", err)
	}
	if !reflect.DeepEqual(expected, execution) {
		return false, fmt.Errorf("%w: supplied partition execution differs from rebuilt immutable identity", ErrInvalidExperimentRecord)
	}
	executionPayload, err := json.Marshal(execution)
	if err != nil {
		return false, fmt.Errorf("encode partition execution: %w", err)
	}
	splitPayload, err := json.Marshal(split)
	if err != nil {
		return false, fmt.Errorf("encode leakage-safe split: %w", err)
	}
	tag, err := tx.Exec(ctx, `INSERT INTO cip.experiment_partition_executions
		(partition_execution_id, experiment_id, trial_id, partition_name,
		 plan_fingerprint, dataset_fingerprint, split_fingerprint, input_fingerprint,
		 range_start, range_end, candle_count, execution_payload, split_payload, created_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12::jsonb,$13::jsonb,$14)
		ON CONFLICT DO NOTHING`,
		execution.ID, experimentID, execution.TrialID, string(execution.Partition),
		execution.PlanFingerprint, execution.DatasetFingerprint, execution.SplitFingerprint,
		execution.InputFingerprint, execution.Range.Start, execution.Range.End,
		execution.CandleCount, string(executionPayload), string(splitPayload), createdAt)
	if err != nil {
		return false, fmt.Errorf("insert immutable partition execution: %w", err)
	}
	if tag.RowsAffected() == 1 {
		return true, nil
	}

	var existingExperimentID, existingExecutionPayload, existingSplitPayload string
	err = tx.QueryRow(ctx, `SELECT experiment_id::text, execution_payload::text, split_payload::text
		FROM cip.experiment_partition_executions
		WHERE partition_execution_id=$1 OR
			(experiment_id=$2 AND trial_id=$3 AND partition_name=$4 AND split_fingerprint=$5)
		FOR SHARE`,
		execution.ID, experimentID, execution.TrialID, string(execution.Partition), execution.SplitFingerprint).
		Scan(&existingExperimentID, &existingExecutionPayload, &existingSplitPayload)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return false, ErrPartitionExecutionConflict
		}
		return false, fmt.Errorf("read existing partition execution after conflict: %w", err)
	}
	var existing experiment.PartitionExecution
	var existingSplit experiment.LeakageSafeSplit
	if err := json.Unmarshal([]byte(existingExecutionPayload), &existing); err != nil {
		return false, fmt.Errorf("decode existing partition execution: %w", err)
	}
	if err := json.Unmarshal([]byte(existingSplitPayload), &existingSplit); err != nil {
		return false, fmt.Errorf("decode existing leakage-safe split: %w", err)
	}
	if existingExperimentID != experimentID || !reflect.DeepEqual(existing, execution) ||
		existingSplit.Fingerprint != split.Fingerprint {
		return false, ErrPartitionExecutionConflict
	}
	return false, nil
}

// Get loads the immutable identity and split, then rebuilds the identity against
// the persisted plan so JSON/column tampering cannot silently alter execution.
func (r *ExperimentPartitionExecutionRepository) Get(
	ctx context.Context,
	experimentID, executionID string,
) (experiment.PartitionExecution, experiment.LeakageSafeSplit, error) {
	if r == nil || r.db == nil {
		return experiment.PartitionExecution{}, experiment.LeakageSafeSplit{}, errors.New("partition execution repository is not initialized")
	}
	if tx == nil {
		return experiment.PartitionExecution{}, experiment.LeakageSafeSplit{}, errors.New("partition execution transaction is required")
	}
	execution, split, err := r.GetInTx(ctx, tx, experimentID, executionID)
	if err != nil {
		return experiment.PartitionExecution{}, experiment.LeakageSafeSplit{}, err
	}
	return execution, split, nil
}

// GetInTx loads and integrity-checks a partition execution using a caller-owned
// transaction, enabling consistent orchestration and evidence reads.
func (r *ExperimentPartitionExecutionRepository) GetInTx(
	ctx context.Context,
	tx pgx.Tx,
	experimentID, executionID string,
) (experiment.PartitionExecution, experiment.LeakageSafeSplit, error) {
	if r == nil || r.db == nil {
		return experiment.PartitionExecution{}, experiment.LeakageSafeSplit{}, errors.New("partition execution repository is not initialized")
	}
	if strings.TrimSpace(experimentID) != experimentID || experimentID == "" ||
		strings.TrimSpace(executionID) != executionID || executionID == "" {
		return experiment.PartitionExecution{}, experiment.LeakageSafeSplit{}, fmt.Errorf("%w: experiment and execution IDs are required", ErrInvalidExperimentRecord)
	}
	tx, err := r.db.Begin(ctx)
	if err != nil {
		return experiment.PartitionExecution{}, experiment.LeakageSafeSplit{}, fmt.Errorf("begin partition execution read: %w", err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()

	var planPayload, executionPayload, splitPayload string
	err = tx.QueryRow(ctx, `SELECT e.plan_payload::text, p.execution_payload::text, p.split_payload::text
		FROM cip.experiment_partition_executions p
		JOIN cip.experiments e ON e.experiment_id=p.experiment_id
		WHERE p.experiment_id=$1 AND p.partition_execution_id=$2`,
		experimentID, executionID).Scan(&planPayload, &executionPayload, &splitPayload)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return experiment.PartitionExecution{}, experiment.LeakageSafeSplit{}, ErrPartitionExecutionNotFound
		}
		return experiment.PartitionExecution{}, experiment.LeakageSafeSplit{}, fmt.Errorf("read persisted partition execution: %w", err)
	}
	var plan experiment.Plan
	var execution experiment.PartitionExecution
	var split experiment.LeakageSafeSplit
	if err := json.Unmarshal([]byte(planPayload), &plan); err != nil {
		return experiment.PartitionExecution{}, experiment.LeakageSafeSplit{}, fmt.Errorf("decode persisted experiment plan: %w", err)
	}
	if err := json.Unmarshal([]byte(executionPayload), &execution); err != nil {
		return experiment.PartitionExecution{}, experiment.LeakageSafeSplit{}, fmt.Errorf("decode persisted partition execution: %w", err)
	}
	if err := json.Unmarshal([]byte(splitPayload), &split); err != nil {
		return experiment.PartitionExecution{}, experiment.LeakageSafeSplit{}, fmt.Errorf("decode persisted leakage-safe split: %w", err)
	}
	expected, _, err := experiment.BuildPartitionExecution(plan, execution.TrialID, split, execution.Partition)
	if err != nil || !reflect.DeepEqual(expected, execution) {
		return experiment.PartitionExecution{}, experiment.LeakageSafeSplit{}, fmt.Errorf("%w: persisted partition execution failed identity verification", ErrInvalidExperimentRecord)
	}
	if err := tx.Commit(ctx); err != nil {
		return experiment.PartitionExecution{}, experiment.LeakageSafeSplit{}, fmt.Errorf("commit partition execution read: %w", err)
	}
	return execution, split, nil
}
