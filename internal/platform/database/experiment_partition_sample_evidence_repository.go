package database

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"time"

	"github.com/Fatih918/crypto-tools/internal/backtest"
	"github.com/Fatih918/crypto-tools/internal/experiment"
	"github.com/jackc/pgx/v5"
)

var (
	ErrPartitionSampleEvidenceNotFound = errors.New("partition sample evidence not found")
	ErrPartitionSampleEvidenceConflict = errors.New("partition execution already has different sample evidence")
	ErrInvalidPartitionSampleEvidence  = errors.New("invalid partition sample evidence record")
)

// ExperimentPartitionSampleEvidenceRepository stores the compact provenance
// artifact. The M13 result repository remains the authoritative trade ledger.
type ExperimentPartitionSampleEvidenceRepository struct {
	db          backtestRunDB
	executions  *ExperimentPartitionExecutionRepository
	results     *BacktestResultRepository
	runs        *BacktestRunRepository
}

func NewExperimentPartitionSampleEvidenceRepository(db backtestRunDB) (*ExperimentPartitionSampleEvidenceRepository, error) {
	if db == nil {
		return nil, errors.New("PostgreSQL database is required")
	}
	executions, err := NewExperimentPartitionExecutionRepository(db)
	if err != nil {
		return nil, err
	}
	results, err := NewBacktestResultRepository(db)
	if err != nil {
		return nil, err
	}
	runs, err := NewBacktestRunRepository(db)
	if err != nil {
		return nil, err
	}
	return &ExperimentPartitionSampleEvidenceRepository{
		db: db, executions: executions, results: results, runs: runs,
	}, nil
}

// Store rebuilds the evidence from persisted execution/event/split data and
// the integrity-verified M13 result before inserting an immutable envelope.
// Identical writes are idempotent; a different artifact for the same execution
// is rejected.
func (r *ExperimentPartitionSampleEvidenceRepository) Store(
	ctx context.Context,
	experimentID, executionID string,
	createdAt time.Time,
) (experiment.PartitionSampleEvidence, bool, error) {
	if r == nil || r.db == nil {
		return experiment.PartitionSampleEvidence{}, false, errors.New("partition sample evidence repository is not initialized")
	}
	if strings.TrimSpace(experimentID) != experimentID || experimentID == "" ||
		strings.TrimSpace(executionID) != executionID || executionID == "" ||
		createdAt.IsZero() || createdAt.Location() != time.UTC {
		return experiment.PartitionSampleEvidence{}, false, fmt.Errorf("%w: canonical IDs and explicit UTC creation time are required", ErrInvalidPartitionSampleEvidence)
	}

	tx, err := r.db.Begin(ctx)
	if err != nil {
		return experiment.PartitionSampleEvidence{}, false, fmt.Errorf("begin partition sample evidence persistence: %w", err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()

	artifact, err := r.rebuild(ctx, tx, experimentID, executionID)
	if err != nil {
		return experiment.PartitionSampleEvidence{}, false, err
	}
	payload, err := json.Marshal(artifact)
	if err != nil {
		return experiment.PartitionSampleEvidence{}, false, fmt.Errorf("encode partition sample evidence: %w", err)
	}
	tag, err := tx.Exec(ctx, `INSERT INTO cip.experiment_partition_sample_evidence
		(experiment_id, partition_execution_id, backtest_run_id, partition_name,
		 evidence_schema_version, evidence_fingerprint, result_fingerprint,
		 sample_count, evidence_payload, created_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9::jsonb,$10)
		ON CONFLICT DO NOTHING`,
		experimentID, executionID, artifact.RunID, string(artifact.Partition),
		artifact.SchemaVersion, artifact.Fingerprint, artifact.ResultFingerprint,
		len(artifact.Windows), string(payload), createdAt)
	if err != nil {
		return experiment.PartitionSampleEvidence{}, false, fmt.Errorf("insert immutable partition sample evidence: %w", err)
	}
	if tag.RowsAffected() == 1 {
		if err := tx.Commit(ctx); err != nil {
			return experiment.PartitionSampleEvidence{}, false, fmt.Errorf("commit partition sample evidence: %w", err)
		}
		return artifact, true, nil
	}

	var existingFingerprint, existingPayload string
	err = tx.QueryRow(ctx, `SELECT evidence_fingerprint, evidence_payload::text
		FROM cip.experiment_partition_sample_evidence
		WHERE experiment_id=$1 AND partition_execution_id=$2
		FOR SHARE`, experimentID, executionID).Scan(&existingFingerprint, &existingPayload)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return experiment.PartitionSampleEvidence{}, false, ErrPartitionSampleEvidenceConflict
		}
		return experiment.PartitionSampleEvidence{}, false, fmt.Errorf("read existing partition sample evidence: %w", err)
	}
	var existing experiment.PartitionSampleEvidence
	if err := strictJSON([]byte(existingPayload), &existing); err != nil {
		return experiment.PartitionSampleEvidence{}, false, fmt.Errorf("%w: decode existing artifact: %v", ErrInvalidPartitionSampleEvidence, err)
	}
	if existingFingerprint != artifact.Fingerprint || !reflect.DeepEqual(existing, artifact) {
		return experiment.PartitionSampleEvidence{}, false, ErrPartitionSampleEvidenceConflict
	}
	if err := tx.Commit(ctx); err != nil {
		return experiment.PartitionSampleEvidence{}, false, fmt.Errorf("commit idempotent evidence lookup: %w", err)
	}
	return existing, false, nil
}

// Get retrieves an artifact only after replaying its provenance against the
// current immutable partition execution, latest successful event, and M13
// result repository's verified reconstruction.
func (r *ExperimentPartitionSampleEvidenceRepository) Get(
	ctx context.Context,
	experimentID, executionID string,
) (experiment.PartitionSampleEvidence, error) {
	if r == nil || r.db == nil {
		return experiment.PartitionSampleEvidence{}, errors.New("partition sample evidence repository is not initialized")
	}
	if strings.TrimSpace(experimentID) != experimentID || experimentID == "" ||
		strings.TrimSpace(executionID) != executionID || executionID == "" {
		return experiment.PartitionSampleEvidence{}, fmt.Errorf("%w: canonical experiment and execution IDs are required", ErrInvalidPartitionSampleEvidence)
	}
	tx, err := r.db.Begin(ctx)
	if err != nil {
		return experiment.PartitionSampleEvidence{}, fmt.Errorf("begin partition sample evidence read: %w", err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()

	var payload, storedFingerprint, storedResultFingerprint, storedRunID, storedPartition string
	var storedSchemaVersion, storedSampleCount int
	err = tx.QueryRow(ctx, `SELECT evidence_payload::text, evidence_fingerprint, result_fingerprint,
		backtest_run_id, partition_name, evidence_schema_version, sample_count
		FROM cip.experiment_partition_sample_evidence
		WHERE experiment_id=$1 AND partition_execution_id=$2`,
		experimentID, executionID).Scan(&payload, &storedFingerprint, &storedResultFingerprint,
		&storedRunID, &storedPartition, &storedSchemaVersion, &storedSampleCount)
	if errors.Is(err, pgx.ErrNoRows) {
		return experiment.PartitionSampleEvidence{}, ErrPartitionSampleEvidenceNotFound
	}
	if err != nil {
		return experiment.PartitionSampleEvidence{}, fmt.Errorf("read persisted partition sample evidence: %w", err)
	}
	var persisted experiment.PartitionSampleEvidence
	if err := strictJSON([]byte(payload), &persisted); err != nil {
		return experiment.PartitionSampleEvidence{}, fmt.Errorf("%w: decode persisted artifact: %v", ErrInvalidPartitionSampleEvidence, err)
	}
	expected, err := r.rebuild(ctx, tx, experimentID, executionID)
	if err != nil {
		return experiment.PartitionSampleEvidence{}, err
	}
	if storedFingerprint != persisted.Fingerprint || storedResultFingerprint != persisted.ResultFingerprint ||
		storedRunID != persisted.RunID || storedPartition != string(persisted.Partition) ||
		storedSchemaVersion != persisted.SchemaVersion || storedSampleCount != len(persisted.Windows) ||
		!reflect.DeepEqual(persisted, expected) {
		return experiment.PartitionSampleEvidence{}, fmt.Errorf("%w: persisted artifact metadata or payload differs from authoritative reconstruction", ErrInvalidPartitionSampleEvidence)
	}
	if err := tx.Commit(ctx); err != nil {
		return experiment.PartitionSampleEvidence{}, fmt.Errorf("commit partition sample evidence read: %w", err)
	}
	return persisted, nil
}

func (r *ExperimentPartitionSampleEvidenceRepository) rebuild(
	ctx context.Context,
	tx pgx.Tx,
	experimentID, executionID string,
) (experiment.PartitionSampleEvidence, error) {
	// Serialize against lifecycle transitions before reading the latest event.
	var lockedID string
	err := tx.QueryRow(ctx, `SELECT partition_execution_id
		FROM cip.experiment_partition_executions
		WHERE experiment_id=$1 AND partition_execution_id=$2
		FOR SHARE`, experimentID, executionID).Scan(&lockedID)
	if errors.Is(err, pgx.ErrNoRows) {
		return experiment.PartitionSampleEvidence{}, ErrPartitionExecutionNotFound
	}
	if err != nil {
		return experiment.PartitionSampleEvidence{}, fmt.Errorf("lock partition execution for evidence: %w", err)
	}

	execution, split, err := r.executions.GetInTx(ctx, tx, experimentID, executionID)
	if err != nil {
		return experiment.PartitionSampleEvidence{}, err
	}
	event, err := r.executions.LatestEventInTx(ctx, tx, experimentID, executionID)
	if err != nil {
		return experiment.PartitionSampleEvidence{}, err
	}
	if event.Type != "succeeded" || event.BacktestRunID == "" {
		return experiment.PartitionSampleEvidence{}, fmt.Errorf("%w: latest partition event is not successful", ErrInvalidPartitionSampleEvidence)
	}

	manifest, err := r.runs.Get(ctx, event.BacktestRunID)
	if err != nil {
		return experiment.PartitionSampleEvidence{}, fmt.Errorf("%w: load M13 run manifest: %v", ErrInvalidPartitionSampleEvidence, err)
	}
	if manifest.Status != backtest.BacktestRunSucceeded || manifest.FinishedAt == nil ||
		!manifest.FinishedAt.Equal(event.OccurredAt) {
		return experiment.PartitionSampleEvidence{}, fmt.Errorf("%w: M13 run is not succeeded at the partition completion timestamp", ErrInvalidPartitionSampleEvidence)
	}

	var persistedResultFingerprint string
	if err := tx.QueryRow(ctx, `SELECT result_fingerprint FROM cip.backtest_run_results WHERE run_id=$1`,
		event.BacktestRunID).Scan(&persistedResultFingerprint); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return experiment.PartitionSampleEvidence{}, fmt.Errorf("%w: M13 result digest is missing", ErrInvalidPartitionSampleEvidence)
		}
		return experiment.PartitionSampleEvidence{}, fmt.Errorf("read M13 result digest: %w", err)
	}
	if persistedResultFingerprint != event.ResultFingerprint {
		return experiment.PartitionSampleEvidence{}, fmt.Errorf("%w: partition event result fingerprint differs from persisted M13 digest", ErrInvalidPartitionSampleEvidence)
	}
	simulation, _, err := r.results.Get(ctx, event.BacktestRunID)
	if err != nil {
		return experiment.PartitionSampleEvidence{}, fmt.Errorf("%w: load integrity-verified M13 result: %v", ErrInvalidPartitionSampleEvidence, err)
	}
	artifact, err := experiment.BuildPartitionSampleEvidence(experimentID, execution, event, split, simulation)
	if err != nil {
		return experiment.PartitionSampleEvidence{}, fmt.Errorf("%w: rebuild domain artifact: %v", ErrInvalidPartitionSampleEvidence, err)
	}
	if err := experiment.ValidatePartitionSampleEvidence(artifact, execution, event, split, simulation); err != nil {
		return experiment.PartitionSampleEvidence{}, fmt.Errorf("%w: validate rebuilt domain artifact: %v", ErrInvalidPartitionSampleEvidence, err)
	}
	return artifact, nil
}
