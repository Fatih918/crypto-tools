package database

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Fatih918/crypto-tools/internal/backtest"
	"github.com/jackc/pgx/v5"
)

// AppendQueuedCancellationInTx records cancellation of a run that has not
// started. It deliberately does not append a synthetic running event.
func (r *BacktestRunRepository) AppendQueuedCancellationInTx(
	ctx context.Context,
	tx pgx.Tx,
	runID string,
	occurredAt time.Time,
) error {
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
	if err := tx.QueryRow(ctx,
		"SELECT manifest::text FROM cip.backtest_runs WHERE run_id = $1 FOR UPDATE",
		runID,
	).Scan(&manifestJSON); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrBacktestRunNotFound
		}
		return fmt.Errorf("lock backtest run manifest for queued cancellation: %w", err)
	}
	manifest, err := decodeBacktestRunManifest([]byte(manifestJSON))
	if err != nil {
		return fmt.Errorf("decode backtest run manifest: %w", err)
	}

	var current backtest.BacktestRunStatus
	var previousAt time.Time
	if err := tx.QueryRow(ctx,
		"SELECT status, occurred_at FROM cip.backtest_run_events WHERE run_id = $1 ORDER BY event_id DESC LIMIT 1",
		runID,
	).Scan(&current, &previousAt); err != nil {
		return fmt.Errorf("read current backtest run state: %w", err)
	}
	previousAt = previousAt.UTC()
	if current != backtest.BacktestRunQueued {
		return fmt.Errorf("%w: queued cancellation requires queued run, got %q", ErrInvalidBacktestRun, current)
	}
	if occurredAt.Before(manifest.CreatedAt) || occurredAt.Before(previousAt) {
		return fmt.Errorf("%w: cancellation timestamp cannot precede creation or prior event", ErrInvalidBacktestRun)
	}
	if _, err := tx.Exec(ctx,
			"INSERT INTO cip.backtest_run_events (run_id, status, occurred_at) VALUES ($1, $2, $3)",
		runID, string(backtest.BacktestRunCancelled), occurredAt,
	); err != nil {
		return fmt.Errorf("append queued backtest cancellation event: %w", err)
	}
	return nil
}
