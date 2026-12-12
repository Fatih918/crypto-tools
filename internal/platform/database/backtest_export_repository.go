package database

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	exportdomain "github.com/Fatih918/crypto-tools/internal/backtest/export"
	"github.com/jackc/pgx/v5"
)

var (
	ErrBacktestExportCancellationRequested = errors.New("backtest export cancellation was requested")
	ErrBacktestExportNotFound              = errors.New("backtest export not found")
	ErrBacktestExportConflict              = errors.New("backtest export already exists")
	ErrInvalidBacktestExport               = errors.New("invalid backtest export")
	ErrBacktestExportRunUnavailable        = errors.New("backtest run result is not available for export")
)

type BacktestExportRepository struct {
	db backtestRunDB
}

func NewBacktestExportRepository(db backtestRunDB) (*BacktestExportRepository, error) {
	if db == nil {
		return nil, errors.New("PostgreSQL database is required")
	}
	return &BacktestExportRepository{db: db}, nil
}

// CreateQueuedInTx creates export metadata and its first lifecycle event in the
// caller's transaction. The run/schema pair is the idempotency identity.
func (r *BacktestExportRepository) CreateQueuedInTx(ctx context.Context, tx pgx.Tx, metadata exportdomain.Metadata) (exportdomain.Metadata, bool, error) {
	if r == nil || r.db == nil || tx == nil {
		return exportdomain.Metadata{}, false, errors.New("export repository and transaction are required")
	}
	metadata.Status = exportdomain.StatusQueued
	metadata.StorageKey = ""
	metadata.ArtifactSHA256 = ""
	metadata.ArtifactBytes = 0
	metadata.AvailableAt = nil
	metadata.FailureCode = ""
	metadata.CreatedAt = metadata.CreatedAt.UTC().Truncate(time.Microsecond)
	metadata.UpdatedAt = metadata.CreatedAt
	if metadata.AttemptCount != 0 {
		return exportdomain.Metadata{}, false, fmt.Errorf("%w: new export attempt count must be zero", ErrInvalidBacktestExport)
	}
	if err := metadata.Validate(); err != nil {
		return exportdomain.Metadata{}, false, fmt.Errorf("%w: %v", ErrInvalidBacktestExport, err)
	}
	var runStatus string
	var hasResult bool
	err := tx.QueryRow(ctx, `
		SELECT event.status, EXISTS(SELECT 1 FROM cip.backtest_run_results result WHERE result.run_id = run.run_id)
		FROM cip.backtest_runs run
		JOIN LATERAL (
			SELECT status FROM cip.backtest_run_events
			WHERE run_id = run.run_id ORDER BY event_id DESC LIMIT 1
		) event ON TRUE
		WHERE run.run_id = $1
		FOR UPDATE OF run
	`, metadata.RunID).Scan(&runStatus, &hasResult)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return exportdomain.Metadata{}, false, ErrBacktestExportRunUnavailable
		}
		return exportdomain.Metadata{}, false, fmt.Errorf("verify export source run: %w", err)
	}
	if runStatus != "succeeded" || !hasResult {
		return exportdomain.Metadata{}, false, ErrBacktestExportRunUnavailable
	}
	var insertedID string
	err = tx.QueryRow(ctx, `
		INSERT INTO cip.backtest_exports
			(export_id, run_id, export_schema_version, status, attempt_count, created_at, updated_at)
		VALUES ($1, $2, $3, 'queued', 0, $4, $4)
		ON CONFLICT (run_id, export_schema_version) DO NOTHING
		RETURNING export_id::text
	`, metadata.ExportID, metadata.RunID, metadata.ExportSchemaVersion, metadata.CreatedAt).Scan(&insertedID)
	created := err == nil
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return exportdomain.Metadata{}, false, fmt.Errorf("insert export metadata: %w", err)
	}
	if created {
		if _, err := tx.Exec(ctx, `INSERT INTO cip.backtest_export_events (export_id, status, occurred_at) VALUES ($1, 'queued', $2)`, insertedID, metadata.CreatedAt); err != nil {
			return exportdomain.Metadata{}, false, fmt.Errorf("append initial export event: %w", err)
		}
	}
	loaded, err := scanBacktestExport(tx.QueryRow(ctx, backtestExportSelect+` WHERE run_id=$1 AND export_schema_version=$2 FOR UPDATE`, metadata.RunID, metadata.ExportSchemaVersion))
	if err != nil {
		return exportdomain.Metadata{}, false, fmt.Errorf("read created or existing export: %w", err)
	}
	return loaded, created, nil
}

const backtestExportSelect = `SELECT export_id::text, run_id, export_schema_version, status, COALESCE(storage_key, ''),
	COALESCE(artifact_sha256, ''), COALESCE(artifact_bytes, 0), attempt_count, COALESCE(failure_code, ''),
	created_at, updated_at, available_at FROM cip.backtest_exports`

func (r *BacktestExportRepository) Get(ctx context.Context, exportID string) (exportdomain.Metadata, error) {
	if r == nil || r.db == nil || strings.TrimSpace(exportID) == "" || strings.TrimSpace(exportID) != exportID {
		return exportdomain.Metadata{}, fmt.Errorf("%w: canonical export ID is required", ErrInvalidBacktestExport)
	}
	metadata, err := scanBacktestExport(r.db.QueryRow(ctx, backtestExportSelect+` WHERE export_id = $1`, exportID))
	if errors.Is(err, pgx.ErrNoRows) {
		return exportdomain.Metadata{}, ErrBacktestExportNotFound
	}
	if err != nil {
		return exportdomain.Metadata{}, fmt.Errorf("get backtest export: %w", err)
	}
	return metadata, nil
}

func scanBacktestExport(row pgx.Row) (exportdomain.Metadata, error) {
	var metadata exportdomain.Metadata
	err := row.Scan(&metadata.ExportID, &metadata.RunID, &metadata.ExportSchemaVersion, &metadata.Status,
		&metadata.StorageKey, &metadata.ArtifactSHA256, &metadata.ArtifactBytes, &metadata.AttemptCount,
		&metadata.FailureCode, &metadata.CreatedAt, &metadata.UpdatedAt, &metadata.AvailableAt)
	if err != nil {
		return exportdomain.Metadata{}, err
	}
	metadata.CreatedAt = metadata.CreatedAt.UTC()
	metadata.UpdatedAt = metadata.UpdatedAt.UTC()
	if metadata.AvailableAt != nil {
		availableAt := metadata.AvailableAt.UTC()
		metadata.AvailableAt = &availableAt
	}
	if err := metadata.Validate(); err != nil {
		return exportdomain.Metadata{}, fmt.Errorf("%w: persisted metadata: %v", ErrInvalidBacktestExport, err)
	}
	return metadata, nil
}

// StartInTx records a worker attempt only while the queue lease is active.
// Reclaimed attempts update the count without duplicating a running event.
func (r *BacktestExportRepository) StartInTx(ctx context.Context, tx pgx.Tx, exportID, jobID, workerID string, startedAt time.Time) error {
	if err := assertExportLease(ctx, tx, jobID, workerID, true); err != nil {
		return err
	}
	var status string
	err := tx.QueryRow(ctx, `SELECT status FROM cip.backtest_exports WHERE export_id=$1 FOR UPDATE`, exportID).Scan(&status)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrBacktestExportNotFound
	}
	if err != nil {
		return fmt.Errorf("lock export for start: %w", err)
	}
	if status == string(exportdomain.StatusRunning) {
		var attempts int
		if err := tx.QueryRow(ctx, "SELECT attempts FROM cip.compute_jobs WHERE id=$1", jobID).Scan(&attempts); err != nil {
			return fmt.Errorf("read reclaimed export job attempt count: %w", err)
		}
		at := startedAt.UTC().Truncate(time.Microsecond)
		if _, err := tx.Exec(ctx, `UPDATE cip.backtest_exports SET attempt_count=$2, updated_at=$3 WHERE export_id=$1`, exportID, attempts, at); err != nil {
			return fmt.Errorf("refresh reclaimed export attempt: %w", err)
		}
		return nil
	}
	if status != string(exportdomain.StatusQueued) {
		return fmt.Errorf("%w: cannot start export in %q state", ErrInvalidBacktestExport, status)
	}
	var attempts int
	if err := tx.QueryRow(ctx, "SELECT attempts FROM cip.compute_jobs WHERE id=$1", jobID).Scan(&attempts); err != nil {
		return fmt.Errorf("read export job attempt count: %w", err)
	}
	at := startedAt.UTC().Truncate(time.Microsecond)
	if _, err := tx.Exec(ctx, `UPDATE cip.backtest_exports SET status='running', attempt_count=$2, updated_at=$3 WHERE export_id=$1`, exportID, attempts, at); err != nil {
		return fmt.Errorf("mark export running: %w", err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO cip.backtest_export_events (export_id, status, occurred_at) VALUES ($1, 'running', $2)`, exportID, at); err != nil {
		return fmt.Errorf("append export running event: %w", err)
	}
	return nil
}

// RetryInTx returns an export to queued; terminal failures become failed.
// The caller must first apply the matching queue transition in the same tx.
func (r *BacktestExportRepository) RetryInTx(ctx context.Context, tx pgx.Tx, exportID string, retry bool, failureCode string, occurredAt time.Time) error {
	var status string
	err := tx.QueryRow(ctx, `SELECT status FROM cip.backtest_exports WHERE export_id=$1 FOR UPDATE`, exportID).Scan(&status)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrBacktestExportNotFound
	}
	if err != nil {
		return fmt.Errorf("lock export for failure: %w", err)
	}
	if status != string(exportdomain.StatusRunning) {
		return fmt.Errorf("%w: cannot fail export in %q state", ErrInvalidBacktestExport, status)
	}
	at := occurredAt.UTC().Truncate(time.Microsecond)
	next := exportdomain.StatusFailed
	if retry {
		next = exportdomain.StatusQueued
		failureCode = ""
	} else if strings.TrimSpace(failureCode) == "" {
		return fmt.Errorf("%w: terminal failure code is required", ErrInvalidBacktestExport)
	}
	if _, err := tx.Exec(ctx, `UPDATE cip.backtest_exports SET status=$2, failure_code=NULLIF($3,''), updated_at=$4 WHERE export_id=$1`, exportID, string(next), failureCode, at); err != nil {
		return fmt.Errorf("update failed export metadata: %w", err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO cip.backtest_export_events (export_id, status, occurred_at, failure_code) VALUES ($1,$2,$3,NULLIF($4,''))`, exportID, string(next), at, failureCode); err != nil {
		return fmt.Errorf("append export failure event: %w", err)
	}
	return nil
}

// PublishAvailableInTx publishes only a durable artifact while the worker
// still owns its queue lease. The caller must commit this with queue completion.
func (r *BacktestExportRepository) PublishAvailableInTx(ctx context.Context, tx pgx.Tx, exportID, jobID, workerID, storageKey, digest string, size int64, availableAt time.Time) error {
	if err := assertExportLease(ctx, tx, jobID, workerID, false); err != nil {
		return err
	}
	var status string
	err := tx.QueryRow(ctx, `SELECT status FROM cip.backtest_exports WHERE export_id=$1 FOR UPDATE`, exportID).Scan(&status)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrBacktestExportNotFound
	}
	if err != nil {
		return fmt.Errorf("lock export for publication: %w", err)
	}
	if status != string(exportdomain.StatusRunning) {
		return fmt.Errorf("%w: cannot publish export in %q state", ErrInvalidBacktestExport, status)
	}
	at := availableAt.UTC().Truncate(time.Microsecond)
	current, err := scanBacktestExport(tx.QueryRow(ctx, backtestExportSelect+` WHERE export_id=$1`, exportID))
	if err != nil {
		return fmt.Errorf("read export metadata for publication: %w", err)
	}
	current.Status = exportdomain.StatusAvailable
	current.StorageKey = storageKey
	current.ArtifactSHA256 = digest
	current.ArtifactBytes = size
	current.FailureCode = ""
	current.AvailableAt = &at
	current.UpdatedAt = at
	if err := current.Validate(); err != nil {
		return fmt.Errorf("%w: invalid artifact metadata: %v", ErrInvalidBacktestExport, err)
	}
	if _, err := tx.Exec(ctx, `UPDATE cip.backtest_exports SET status='available', storage_key=$2, artifact_sha256=$3, artifact_bytes=$4, failure_code=NULL, available_at=$5, updated_at=$5 WHERE export_id=$1`, exportID, storageKey, digest, size, at); err != nil {
		return fmt.Errorf("publish export metadata: %w", err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO cip.backtest_export_events (export_id, status, occurred_at, artifact_sha256) VALUES ($1,'available',$2,$3)`, exportID, at, digest); err != nil {
		return fmt.Errorf("append export available event: %w", err)
	}
	return nil
}

func assertExportLease(ctx context.Context, tx pgx.Tx, jobID, workerID string, allowCancellation bool) error {
	if tx == nil || strings.TrimSpace(jobID) == "" || strings.TrimSpace(workerID) == "" {
		return fmt.Errorf("%w: transaction, job ID and worker ID are required", ErrInvalidBacktestExport)
	}
	var status, owner string
	var active, cancelled bool
	err := tx.QueryRow(ctx, `SELECT status, COALESCE(lease_owner,''), lease_expires_at > NOW(), cancel_requested_at IS NOT NULL FROM cip.compute_jobs WHERE id=$1 FOR UPDATE`, jobID).Scan(&status, &owner, &active, &cancelled)
	if errors.Is(err, pgx.ErrNoRows) {
		return errors.New("export queue job not found")
	}
	if err != nil {
		return fmt.Errorf("verify export queue lease: %w", err)
	}
	if cancelled && !allowCancellation {
		return ErrBacktestExportCancellationRequested
	}
	if status != "running" || owner != workerID || !active {
		return errors.New("export queue lease is not active")
	}
	return nil
}
