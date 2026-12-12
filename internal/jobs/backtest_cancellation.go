package jobs

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
)

// RequestBacktestCancellationInTx locks the matching backtest queue row and
// either cancels queued work immediately or persists a cooperative request for
// a running worker. The caller owns the transaction and must acquire this
// queue lock before locking the corresponding backtest run row.
func (r *Repository) RequestBacktestCancellationInTx(
	ctx context.Context,
	tx pgx.Tx,
	jobType string,
	correlationID string,
) (string, bool, error) {
	if r == nil || tx == nil || strings.TrimSpace(jobType) == "" ||
		strings.TrimSpace(correlationID) == "" || strings.TrimSpace(correlationID) != correlationID {
		return "", false, fmt.Errorf("%w: repository, transaction, job type and canonical correlation ID are required", ErrInvalidRequest)
	}

	var jobID, status string
	var cancellationRequested bool
	err := tx.QueryRow(ctx, `
		SELECT id::text, status, cancel_requested_at IS NOT NULL
		FROM cip.compute_jobs
		WHERE job_type = $1 AND correlation_id = $2
		FOR UPDATE
	`, jobType, correlationID).Scan(&jobID, &status, &cancellationRequested)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, ErrNotFound
	}
	if err != nil {
		return "", false, fmt.Errorf("lock backtest queue job for cancellation: %w", err)
	}

	switch status {
	case "queued":
		tag, updateErr := tx.Exec(ctx, `
			UPDATE cip.compute_jobs
			SET status = 'cancelled', completed_at = NOW(), updated_at = NOW()
			WHERE id = $1 AND status = 'queued'
		`, jobID)
		if updateErr != nil {
			return "", false, fmt.Errorf("cancel queued backtest job: %w", updateErr)
		}
		if tag.RowsAffected() != 1 {
			return "", false, ErrLeaseLost
		}
		return "cancelled", true, nil
	case "running":
		if cancellationRequested {
			return "running", false, nil
		}
		tag, updateErr := tx.Exec(ctx, `
			UPDATE cip.compute_jobs
			SET cancel_requested_at = NOW(), updated_at = NOW()
			WHERE id = $1 AND status = 'running' AND cancel_requested_at IS NULL
		`, jobID)
		if updateErr != nil {
			return "", false, fmt.Errorf("request running backtest cancellation: %w", updateErr)
		}
		if tag.RowsAffected() != 1 {
			return "", false, ErrLeaseLost
		}
		return "running", true, nil
	case "cancelled":
		return "cancelled", false, nil
	case "succeeded", "failed":
		return status, false, nil
	default:
		return "", false, fmt.Errorf("%w: unsupported queue status %q", ErrInvalidRequest, status)
	}
}
