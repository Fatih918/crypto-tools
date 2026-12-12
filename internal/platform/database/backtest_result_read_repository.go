package database

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
)

const (
	DefaultBacktestResultPageSize = 50
	MaxBacktestResultPageSize     = 100
)

type BacktestResultSummary struct {
	RunID               string          `json:"run_id"`
	ResultFingerprint   string          `json:"result_fingerprint"`
	ResultSchemaVersion int             `json:"result_schema_version"`
	TradeCount          int64           `json:"trade_count"`
	EquityPointCount    int64           `json:"equity_point_count"`
	CarryRecordCount    int64           `json:"carry_record_count"`
	RejectionCount      int64           `json:"rejection_count"`
	Metrics             json.RawMessage `json:"metrics"`
}

type BacktestResultPage struct {
	Items      []json.RawMessage `json:"items"`
	Limit      int               `json:"limit"`
	NextCursor string            `json:"next_cursor,omitempty"`
}

type resultCursor struct {
	RunID  string `json:"r"`
	Ledger string `json:"l"`
	Key    string `json:"k"`
}

func encodeResultCursor(cursor resultCursor) string {
	payload, _ := json.Marshal(cursor)
	return base64.RawURLEncoding.EncodeToString(payload)
}

func decodeResultCursor(value, runID, ledger string) (string, error) {
	if value == "" {
		return "", nil
	}
	payload, err := base64.RawURLEncoding.DecodeString(value)
	if err != nil {
		return "", fmt.Errorf("%w: invalid cursor", ErrInvalidBacktestResult)
	}
	var cursor resultCursor
	if err := json.Unmarshal(payload, &cursor); err != nil || cursor.RunID != runID || cursor.Ledger != ledger || cursor.Key == "" {
		return "", fmt.Errorf("%w: cursor mismatch", ErrInvalidBacktestResult)
	}
	return cursor.Key, nil
}

func (r *BacktestResultRepository) ReadSummary(ctx context.Context, runID string) (BacktestResultSummary, error) {
	if r == nil || r.db == nil {
		return BacktestResultSummary{}, errors.New("backtest result repository is not initialized")
	}
	if strings.TrimSpace(runID) == "" || strings.TrimSpace(runID) != runID {
		return BacktestResultSummary{}, fmt.Errorf("%w: canonical run ID required", ErrInvalidBacktestResult)
	}
	var summary BacktestResultSummary
	err := r.db.QueryRow(ctx, `
		SELECT rr.run_id, rr.result_fingerprint, rr.result_schema_version,
			(SELECT count(*) FROM cip.backtest_trade_records t WHERE t.run_id = rr.run_id),
			(SELECT count(*) FROM cip.backtest_equity_points e WHERE e.run_id = rr.run_id),
			(SELECT count(*) FROM cip.backtest_carry_records c WHERE c.run_id = rr.run_id),
			(SELECT count(*) FROM cip.backtest_order_rejections x WHERE x.run_id = rr.run_id),
			m.payload::text
		FROM cip.backtest_run_results rr
		JOIN cip.backtest_performance_metrics m ON m.run_id = rr.run_id
		WHERE rr.run_id = $1 AND rr.result_schema_version = $2`, runID, backtestResultSchemaVersion).
		Scan(&summary.RunID, &summary.ResultFingerprint, &summary.ResultSchemaVersion,
			&summary.TradeCount, &summary.EquityPointCount, &summary.CarryRecordCount,
			&summary.RejectionCount, &summary.Metrics)
	if errors.Is(err, pgx.ErrNoRows) {
		return summary, ErrBacktestResultNotFound
	}
	if err != nil {
		return summary, fmt.Errorf("read result summary: %w", err)
	}
	if !json.Valid(summary.Metrics) {
		return summary, fmt.Errorf("%w: invalid metrics payload", ErrInvalidBacktestResult)
	}
	return summary, nil
}

// ReadPage uses stable keyset ordering and never materializes more than limit+1 rows.
func (r *BacktestResultRepository) ReadPage(ctx context.Context, runID, ledger, cursor string, limit int) (BacktestResultPage, error) {
	if r == nil || r.db == nil {
		return BacktestResultPage{}, errors.New("backtest result repository is not initialized")
	}
	var exists int
	err := r.db.QueryRow(ctx, "SELECT 1 FROM cip.backtest_run_results WHERE run_id = $1", runID).Scan(&exists)
	if errors.Is(err, pgx.ErrNoRows) {
		return BacktestResultPage{}, ErrBacktestResultNotFound
	}
	if err != nil {
		return BacktestResultPage{}, fmt.Errorf("check result existence: %w", err)
	}
	if r == nil || r.db == nil {
		return BacktestResultPage{}, errors.New("backtest result repository is not initialized")
	}
	if strings.TrimSpace(runID) == "" || strings.TrimSpace(runID) != runID {
		return BacktestResultPage{}, fmt.Errorf("%w: canonical run ID required", ErrInvalidBacktestResult)
	}
	if limit == 0 {
		limit = DefaultBacktestResultPageSize
	}
	if limit < 1 || limit > MaxBacktestResultPageSize {
		return BacktestResultPage{}, fmt.Errorf("%w: page limit out of range", ErrInvalidBacktestResult)
	}
	key, err := decodeResultCursor(cursor, runID, ledger)
	if err != nil {
		return BacktestResultPage{}, err
	}

	var query string
	switch ledger {
	case "trades":
		query = `SELECT payload::text, trade_id
			FROM cip.backtest_trade_records
			WHERE run_id = $1 AND ($2 = '' OR trade_id > $2)
			ORDER BY trade_id LIMIT $3`
	case "equity":
		query = `SELECT jsonb_build_object('at', observed_at, 'cash', cash, 'equity', equity, 'open_positions', open_positions)::text, point_index::text
			FROM cip.backtest_equity_points
			WHERE run_id = $1 AND ($2 = '' OR point_index > $2::bigint)
			ORDER BY point_index LIMIT $3`
	case "carry":
		query = `SELECT payload::text,
				to_char(occurred_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS.US') || 'Z|' || record_id
			FROM cip.backtest_carry_records
			WHERE run_id = $1 AND ($2 = '' OR (occurred_at, record_id) > ((split_part($2, '|', 1) || 'Z')::timestamptz, split_part($2, '|', 2)))
			ORDER BY occurred_at, record_id LIMIT $3`
	case "rejections":
		query = `SELECT jsonb_build_object('candidate_id', candidate_id, 'at', occurred_at, 'reason', reason)::text, rejection_index::text
			FROM cip.backtest_order_rejections
			WHERE run_id = $1 AND ($2 = '' OR rejection_index > $2::bigint)
			ORDER BY rejection_index LIMIT $3`
	default:
		return BacktestResultPage{}, fmt.Errorf("%w: unsupported ledger", ErrInvalidBacktestResult)
	}

	rows, err := r.db.Query(ctx, query, runID, key, limit+1)
	if err != nil {
		return BacktestResultPage{}, fmt.Errorf("query result page: %w", err)
	}
	defer rows.Close()

	page := BacktestResultPage{Items: make([]json.RawMessage, 0, limit), Limit: limit}
	lastKey := ""
	for rows.Next() {
		var payload, itemKey string
		if err := rows.Scan(&payload, &itemKey); err != nil {
			return BacktestResultPage{}, err
		}
		if len(page.Items) == limit {
			page.NextCursor = encodeResultCursor(resultCursor{RunID: runID, Ledger: ledger, Key: lastKey})
			break
		}
		if !json.Valid([]byte(payload)) {
			return BacktestResultPage{}, fmt.Errorf("%w: invalid row JSON", ErrInvalidBacktestResult)
		}
		page.Items = append(page.Items, json.RawMessage(payload))
		lastKey = itemKey
	}
	if err := rows.Err(); err != nil {
		return BacktestResultPage{}, err
	}
	return page, nil
}
