package database

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

const maxBacktestExportReferencePage = 500

// ListAvailableStorageKeys returns a bounded keyset page of authoritative
// artifact references. The cursor is an opaque storage key; an empty cursor
// starts at the first key.
func (r *BacktestExportRepository) ListAvailableStorageKeys(ctx context.Context, after string, limit int) ([]string, error) {
	if r == nil || r.db == nil {
		return nil, errors.New("export repository is not initialized")
	}
	if limit < 1 || limit > maxBacktestExportReferencePage {
		return nil, fmt.Errorf("%w: reference page limit must be between 1 and %d", ErrInvalidBacktestExport, maxBacktestExportReferencePage)
	}
	if strings.TrimSpace(after) != after {
		return nil, fmt.Errorf("%w: invalid storage-key cursor", ErrInvalidBacktestExport)
	}
	rows, err := r.db.Query(ctx, `
		SELECT storage_key
		FROM cip.backtest_exports
		WHERE status = 'available'
		  AND storage_key IS NOT NULL
		  AND ($1 = '' OR storage_key > $1)
		ORDER BY storage_key
		LIMIT $2
	`, after, limit)
	if err != nil {
		return nil, fmt.Errorf("list available export artifact references: %w", err)
	}
	defer rows.Close()
	keys := make([]string, 0, limit)
	for rows.Next() {
		var key string
		if err := rows.Scan(&key); err != nil {
			return nil, fmt.Errorf("scan available export artifact reference: %w", err)
		}
		keys = append(keys, key)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate available export artifact references: %w", err)
	}
	return keys, nil
}

var ErrBacktestExportReferenceLimitExceeded = errors.New("available export reference limit exceeded")

// ReadAvailableStorageKeys reads one bounded, statement-consistent snapshot of
// authoritative available artifact references. The query is ordered and capped
// at max+1 so callers can fail closed instead of accepting a truncated set.
func (r *BacktestExportRepository) ReadAvailableStorageKeys(ctx context.Context, max int) ([]string, error) {
	if r == nil || r.db == nil {
		return nil, errors.New("export repository is not initialized")
	}
	if max < 1 || max > 100000 {
		return nil, fmt.Errorf("%w: reference limit must be between 1 and 100000", ErrInvalidBacktestExport)
	}
	rows, err := r.db.Query(ctx, `
		SELECT storage_key
		FROM cip.backtest_exports
		WHERE status = 'available' AND storage_key IS NOT NULL
		ORDER BY storage_key
		LIMIT $1
	`, max+1)
	if err != nil {
		return nil, fmt.Errorf("read available export artifact reference snapshot: %w", err)
	}
	defer rows.Close()
	keys := make([]string, 0, max)
	for rows.Next() {
		var key string
		if err := rows.Scan(&key); err != nil {
			return nil, fmt.Errorf("scan available export artifact reference: %w", err)
		}
		if len(keys) == max {
			return nil, ErrBacktestExportReferenceLimitExceeded
		}
		keys = append(keys, key)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate available export artifact reference snapshot: %w", err)
	}
	return keys, nil
}
