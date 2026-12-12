package database

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/Fatih918/crypto-tools/internal/backtest"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

var (
	ErrBacktestRunNotFound = errors.New("backtest run not found")
	ErrBacktestRunConflict = errors.New("backtest run already exists")
	ErrInvalidBacktestRun  = errors.New("invalid backtest run")
)

type backtestRunDB interface {
	Begin(context.Context) (pgx.Tx, error)
	Query(context.Context, string, ...any) (pgx.Rows, error)
	QueryRow(context.Context, string, ...any) pgx.Row
}

// BacktestRunRepository persists immutable run manifests and append-only
// lifecycle events. It accepts pools and transactions that implement pgx APIs.
type BacktestRunRepository struct {
	db backtestRunDB
}

func NewBacktestRunRepository(db backtestRunDB) (*BacktestRunRepository, error) {
	if db == nil {
		return nil, errors.New("PostgreSQL database is required")
	}
	return &BacktestRunRepository{db: db}, nil
}

// Create stores a queued manifest and its initial lifecycle event atomically.
// A run's manifest is never updated; later status changes are separate events.
func (r *BacktestRunRepository) Create(ctx context.Context, manifest backtest.BacktestRunManifest) error {
	if r == nil || r.db == nil {
		return errors.New("backtest run repository is not initialized")
	}
	if manifest.Status != backtest.BacktestRunQueued || manifest.StartedAt != nil || manifest.FinishedAt != nil {
		return fmt.Errorf("%w: new run must start in queued state", ErrInvalidBacktestRun)
	}
	if err := manifest.Validate(); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidBacktestRun, err)
	}
	if strings.TrimSpace(manifest.RunID) != manifest.RunID {
		return fmt.Errorf("%w: run ID must be canonical", ErrInvalidBacktestRun)
	}
	manifest.CreatedAt = manifest.CreatedAt.UTC().Truncate(time.Microsecond)
	serialized, err := json.Marshal(manifest)
	if err != nil {
		return fmt.Errorf("serialize backtest run manifest: %w", err)
	}

	tx, err := r.db.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin backtest run creation: %w", err)
	}
	defer tx.Rollback(ctx)

	_, err = tx.Exec(ctx, "INSERT INTO cip.backtest_runs (run_id, manifest_schema_version, input_fingerprint, manifest, created_at) VALUES ($1, $2, $3, $4::jsonb, $5)",
		manifest.RunID, manifest.SchemaVersion, manifest.InputFingerprint, string(serialized), manifest.CreatedAt)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return fmt.Errorf("%w: %s", ErrBacktestRunConflict, manifest.RunID)
		}
		return fmt.Errorf("insert backtest run manifest: %w", err)
	}
	if _, err := tx.Exec(ctx, "INSERT INTO cip.backtest_run_events (run_id, status, occurred_at) VALUES ($1, $2, $3)",
		manifest.RunID, string(backtest.BacktestRunQueued), manifest.CreatedAt); err != nil {
		return fmt.Errorf("insert initial backtest run event: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit backtest run creation: %w", err)
	}
	return nil
}

// AppendStatus appends one legal lifecycle transition. The row lock serializes
// competing workers so two terminal transitions cannot both be accepted.
func (r *BacktestRunRepository) AppendStatus(ctx context.Context, runID string, status backtest.BacktestRunStatus, occurredAt time.Time) error {
	if r == nil || r.db == nil {
		return errors.New("backtest run repository is not initialized")
	}
	if strings.TrimSpace(runID) == "" || strings.TrimSpace(runID) != runID {
		return fmt.Errorf("%w: canonical run ID is required", ErrInvalidBacktestRun)
	}
	if err := validateBacktestRunStatusTimestamp(occurredAt); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidBacktestRun, err)
	}
	if status != backtest.BacktestRunRunning &&
		status != backtest.BacktestRunSucceeded &&
		status != backtest.BacktestRunFailed &&
		status != backtest.BacktestRunCancelled {
		return fmt.Errorf("%w: unsupported next status %q", ErrInvalidBacktestRun, status)
	}

	tx, err := r.db.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin backtest run transition: %w", err)
	}
	defer tx.Rollback(ctx)

	var manifestJSON string
	if err := tx.QueryRow(ctx, "SELECT manifest::text FROM cip.backtest_runs WHERE run_id = $1 FOR UPDATE", runID).Scan(&manifestJSON); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrBacktestRunNotFound
		}
		return fmt.Errorf("lock backtest run manifest: %w", err)
	}
	manifest, err := decodeBacktestRunManifest([]byte(manifestJSON))
	if err != nil {
		return fmt.Errorf("decode backtest run manifest: %w", err)
	}
	var current backtest.BacktestRunStatus
	var previousAt time.Time
	if err := tx.QueryRow(ctx, "SELECT status, occurred_at FROM cip.backtest_run_events WHERE run_id = $1 ORDER BY event_id DESC LIMIT 1", runID).Scan(&current, &previousAt); err != nil {
		return fmt.Errorf("read current backtest run state: %w", err)
	}
	previousAt = previousAt.UTC()
	if err := validateBacktestRunTransition(current, status, occurredAt, manifest.CreatedAt, previousAt); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidBacktestRun, err)
	}
	if _, err := tx.Exec(ctx, "INSERT INTO cip.backtest_run_events (run_id, status, occurred_at) VALUES ($1, $2, $3)", runID, string(status), occurredAt); err != nil {
		return fmt.Errorf("append backtest run lifecycle event: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit backtest run transition: %w", err)
	}
	return nil
}

// AppendStatusInTx appends a legal lifecycle transition using a caller-owned
// transaction. It never commits or rolls back the transaction.
func (r *BacktestRunRepository) AppendStatusInTx(ctx context.Context, tx pgx.Tx, runID string, status backtest.BacktestRunStatus, occurredAt time.Time) error {
	if r == nil || r.db == nil || tx == nil {
		return errors.New("backtest run repository and transaction are required")
	}
	if strings.TrimSpace(runID) == "" || strings.TrimSpace(runID) != runID {
		return fmt.Errorf("%w: canonical run ID is required", ErrInvalidBacktestRun)
	}
	if err := validateBacktestRunStatusTimestamp(occurredAt); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidBacktestRun, err)
	}
	if status != backtest.BacktestRunRunning &&
		status != backtest.BacktestRunSucceeded &&
		status != backtest.BacktestRunFailed &&
		status != backtest.BacktestRunCancelled {
		return fmt.Errorf("%w: unsupported next status %q", ErrInvalidBacktestRun, status)
	}

	var manifestJSON string
	if err := tx.QueryRow(ctx, "SELECT manifest::text FROM cip.backtest_runs WHERE run_id = $1 FOR UPDATE", runID).Scan(&manifestJSON); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrBacktestRunNotFound
		}
		return fmt.Errorf("lock backtest run manifest: %w", err)
	}
	manifest, err := decodeBacktestRunManifest([]byte(manifestJSON))
	if err != nil {
		return fmt.Errorf("decode backtest run manifest: %w", err)
	}
	var current backtest.BacktestRunStatus
	var previousAt time.Time
	if err := tx.QueryRow(ctx, "SELECT status, occurred_at FROM cip.backtest_run_events WHERE run_id = $1 ORDER BY event_id DESC LIMIT 1", runID).Scan(&current, &previousAt); err != nil {
		return fmt.Errorf("read current backtest run state: %w", err)
	}
	previousAt = previousAt.UTC()
	if err := validateBacktestRunTransition(current, status, occurredAt, manifest.CreatedAt, previousAt); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidBacktestRun, err)
	}
	if _, err := tx.Exec(ctx, "INSERT INTO cip.backtest_run_events (run_id, status, occurred_at) VALUES ($1, $2, $3)", runID, string(status), occurredAt); err != nil {
		return fmt.Errorf("append backtest run lifecycle event: %w", err)
	}
	return nil
}

// EnsureRunningInTx transitions a queued run to running, or leaves an
// already-running run unchanged when a retry obtains a fresh queue lease.
// Retry attempts do not create duplicate running lifecycle events.
func (r *BacktestRunRepository) EnsureRunningInTx(ctx context.Context, tx pgx.Tx, runID string, occurredAt time.Time) error {
	if r == nil || r.db == nil || tx == nil {
		return errors.New("backtest run repository and transaction are required")
	}
	if strings.TrimSpace(runID) == "" || strings.TrimSpace(runID) != runID {
		return fmt.Errorf("%w: canonical run ID is required", ErrInvalidBacktestRun)
	}
	if err := validateBacktestRunStatusTimestamp(occurredAt); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidBacktestRun, err)
	}

	var manifestJSON string
	if err := tx.QueryRow(ctx, "SELECT manifest::text FROM cip.backtest_runs WHERE run_id = $1 FOR UPDATE", runID).Scan(&manifestJSON); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrBacktestRunNotFound
		}
		return fmt.Errorf("lock backtest run manifest: %w", err)
	}
	manifest, err := decodeBacktestRunManifest([]byte(manifestJSON))
	if err != nil {
		return fmt.Errorf("decode backtest run manifest: %w", err)
	}
	var current backtest.BacktestRunStatus
	var previousAt time.Time
	if err := tx.QueryRow(ctx, "SELECT status, occurred_at FROM cip.backtest_run_events WHERE run_id = $1 ORDER BY event_id DESC LIMIT 1", runID).Scan(&current, &previousAt); err != nil {
		return fmt.Errorf("read current backtest run state: %w", err)
	}
	previousAt = previousAt.UTC()

	switch current {
	case backtest.BacktestRunQueued:
		if err := validateBacktestRunTransition(current, backtest.BacktestRunRunning, occurredAt, manifest.CreatedAt, previousAt); err != nil {
			return fmt.Errorf("%w: %v", ErrInvalidBacktestRun, err)
		}
		if _, err := tx.Exec(ctx, "INSERT INTO cip.backtest_run_events (run_id, status, occurred_at) VALUES ($1, $2, $3)", runID, string(backtest.BacktestRunRunning), occurredAt); err != nil {
			return fmt.Errorf("append running backtest lifecycle event: %w", err)
		}
		return nil
	case backtest.BacktestRunRunning:
		if occurredAt.Before(previousAt) {
			return fmt.Errorf("%w: retry start timestamp cannot precede the existing running event", ErrInvalidBacktestRun)
		}
		return nil
	default:
		return fmt.Errorf("%w: cannot start backtest run from terminal status %q", ErrInvalidBacktestRun, current)
	}
}

// Get reconstructs lifecycle timestamps from the append-only event stream and
// validates the resulting manifest before returning it.
func (r *BacktestRunRepository) Get(ctx context.Context, runID string) (backtest.BacktestRunManifest, error) {
	if r == nil || r.db == nil {
		return backtest.BacktestRunManifest{}, errors.New("backtest run repository is not initialized")
	}
	var manifestJSON, fingerprint string
	var schemaVersion int
	err := r.db.QueryRow(ctx, "SELECT manifest::text, input_fingerprint, manifest_schema_version FROM cip.backtest_runs WHERE run_id = $1", runID).Scan(&manifestJSON, &fingerprint, &schemaVersion)
	if errors.Is(err, pgx.ErrNoRows) {
		return backtest.BacktestRunManifest{}, ErrBacktestRunNotFound
	}
	if err != nil {
		return backtest.BacktestRunManifest{}, fmt.Errorf("read backtest run manifest: %w", err)
	}
	manifest, err := decodeBacktestRunManifest([]byte(manifestJSON))
	if err != nil {
		return backtest.BacktestRunManifest{}, fmt.Errorf("decode backtest run manifest: %w", err)
	}
	if manifest.InputFingerprint != fingerprint || manifest.SchemaVersion != schemaVersion {
		return backtest.BacktestRunManifest{}, fmt.Errorf("%w: indexed schema version or input fingerprint differs from manifest", ErrInvalidBacktestRun)
	}

	rows, err := r.db.Query(ctx, "SELECT status, occurred_at FROM cip.backtest_run_events WHERE run_id = $1 ORDER BY event_id", runID)
	if err != nil {
		return backtest.BacktestRunManifest{}, fmt.Errorf("read backtest run lifecycle: %w", err)
	}
	defer rows.Close()

	var current backtest.BacktestRunStatus
	var previousAt time.Time
	for rows.Next() {
		var next backtest.BacktestRunStatus
		var occurredAt time.Time
		if err := rows.Scan(&next, &occurredAt); err != nil {
			return backtest.BacktestRunManifest{}, fmt.Errorf("scan backtest run lifecycle: %w", err)
		}
		// PostgreSQL timestamptz preserves the instant, not Go's time.Location
		// identity. Normalize database values before enforcing the UTC contract.
		occurredAt = occurredAt.UTC()
		if current == "" {
			if next != backtest.BacktestRunQueued || !occurredAt.Equal(manifest.CreatedAt) {
				return backtest.BacktestRunManifest{}, fmt.Errorf("%w: invalid initial lifecycle event", ErrInvalidBacktestRun)
			}
		} else if err := validateBacktestRunTransition(current, next, occurredAt, manifest.CreatedAt, previousAt); err != nil {
			return backtest.BacktestRunManifest{}, fmt.Errorf("%w: invalid lifecycle history: %v", ErrInvalidBacktestRun, err)
		}
		switch next {
		case backtest.BacktestRunRunning:
			timestamp := occurredAt.UTC()
			manifest.StartedAt = &timestamp
		case backtest.BacktestRunSucceeded, backtest.BacktestRunFailed, backtest.BacktestRunCancelled:
			timestamp := occurredAt.UTC()
			manifest.FinishedAt = &timestamp
		}
		current, previousAt = next, occurredAt
	}
	if err := rows.Err(); err != nil {
		return backtest.BacktestRunManifest{}, fmt.Errorf("iterate backtest run lifecycle: %w", err)
	}
	if current == "" {
		return backtest.BacktestRunManifest{}, fmt.Errorf("%w: lifecycle history is empty", ErrInvalidBacktestRun)
	}
	manifest.Status = current
	if err := manifest.Validate(); err != nil {
		return backtest.BacktestRunManifest{}, fmt.Errorf("%w: %v", ErrInvalidBacktestRun, err)
	}
	return manifest, nil
}

func decodeBacktestRunManifest(payload []byte) (backtest.BacktestRunManifest, error) {
	var manifest backtest.BacktestRunManifest
	decoder := json.NewDecoder(bytes.NewReader(payload))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&manifest); err != nil {
		return backtest.BacktestRunManifest{}, err
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		if err == nil {
			return backtest.BacktestRunManifest{}, errors.New("manifest JSON contains multiple values")
		}
		return backtest.BacktestRunManifest{}, err
	}
	return manifest, nil
}

func validateBacktestRunStatusTimestamp(timestamp time.Time) error {
	if timestamp.IsZero() || timestamp.Location() != time.UTC {
		return errors.New("lifecycle timestamp must be explicit UTC")
	}
	return nil
}

func validateBacktestRunTransition(current, next backtest.BacktestRunStatus, occurredAt, createdAt, previousAt time.Time) error {
	if err := validateBacktestRunStatusTimestamp(occurredAt); err != nil {
		return err
	}
	if occurredAt.Before(createdAt) || occurredAt.Before(previousAt) {
		return errors.New("lifecycle timestamp cannot precede creation or prior event")
	}
	switch current {
	case backtest.BacktestRunQueued:
		if next != backtest.BacktestRunRunning && next != backtest.BacktestRunCancelled {
			return fmt.Errorf("queued run can only transition to running or cancelled, got %q", next)
		}
	case backtest.BacktestRunRunning:
		switch next {
		case backtest.BacktestRunSucceeded, backtest.BacktestRunFailed, backtest.BacktestRunCancelled:
		default:
			return fmt.Errorf("running run requires one terminal status, got %q", next)
		}
	default:
		return fmt.Errorf("terminal run cannot transition from %q", current)
	}
	return nil
}

// CreateInTx inserts a queued manifest and its initial lifecycle event using a
// caller-owned transaction. It never commits or rolls back that transaction.
func (r *BacktestRunRepository) CreateInTx(ctx context.Context, tx pgx.Tx, manifest backtest.BacktestRunManifest) error {
	if r == nil || r.db == nil || tx == nil {
		return errors.New("repository and transaction are required")
	}
	if manifest.Status != backtest.BacktestRunQueued || manifest.StartedAt != nil || manifest.FinishedAt != nil {
		return fmt.Errorf("%w: new run must start in queued state", ErrInvalidBacktestRun)
	}
	if err := manifest.Validate(); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidBacktestRun, err)
	}
	if strings.TrimSpace(manifest.RunID) != manifest.RunID {
		return fmt.Errorf("%w: run ID must be canonical", ErrInvalidBacktestRun)
	}
	manifest.CreatedAt = manifest.CreatedAt.UTC().Truncate(time.Microsecond)
	serialized, err := json.Marshal(manifest)
	if err != nil {
		return fmt.Errorf("serialize backtest run manifest: %w", err)
	}
	_, err = tx.Exec(ctx, "INSERT INTO cip.backtest_runs (run_id, manifest_schema_version, input_fingerprint, manifest, created_at) VALUES ($1, $2, $3, $4::jsonb, $5)",
		manifest.RunID, manifest.SchemaVersion, manifest.InputFingerprint, string(serialized), manifest.CreatedAt)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return fmt.Errorf("%w: %s", ErrBacktestRunConflict, manifest.RunID)
		}
		return fmt.Errorf("insert backtest run manifest: %w", err)
	}
	if _, err := tx.Exec(ctx, "INSERT INTO cip.backtest_run_events (run_id, status, occurred_at) VALUES ($1, $2, $3)",
		manifest.RunID, string(backtest.BacktestRunQueued), manifest.CreatedAt); err != nil {
		return fmt.Errorf("insert initial backtest run event: %w", err)
	}
	return nil
}
