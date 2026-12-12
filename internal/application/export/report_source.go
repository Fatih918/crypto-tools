// Package export assembles bounded, persisted backtest result rows for XLSX generation.
package export

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/Fatih918/crypto-tools/internal/platform/database"
)

var (
	ErrInvalidReportSource = errors.New("invalid backtest export report source")
	ErrReportRowLimit      = errors.New("backtest export report row limit exceeded")
)

const (
	TradeLedger  = "trades"
	EquityLedger = "equity"
)

type ResultReader interface {
	ReadSummary(context.Context, string) (database.BacktestResultSummary, error)
	ReadPage(context.Context, string, string, string, int) (database.BacktestResultPage, error)
}

type RowWriter func(json.RawMessage) error

type ReportSource struct {
	reader   ResultReader
	pageSize int
	maxRows  int64
}

func NewReportSource(reader ResultReader, pageSize int, maxRows int64) (*ReportSource, error) {
	if reader == nil || pageSize < 1 || pageSize > 100 || maxRows < 1 {
		return nil, fmt.Errorf("%w: reader, page size 1..100 and positive row limit are required", ErrInvalidReportSource)
	}
	return &ReportSource{reader: reader, pageSize: pageSize, maxRows: maxRows}, nil
}

// StreamLedger emits persisted rows in repository keyset order. It never
// materializes more than one bounded page and rejects cursor stalls.
func (s *ReportSource) StreamLedger(ctx context.Context, runID, ledger string, write RowWriter) (int64, error) {
	if s == nil || s.reader == nil || write == nil || runID == "" || (ledger != TradeLedger && ledger != EquityLedger) {
		return 0, fmt.Errorf("%w: initialized source, canonical run ID, supported ledger and writer are required", ErrInvalidReportSource)
	}
	var total int64
	cursor := ""
	for {
		if err := ctx.Err(); err != nil {
			return total, err
		}
		page, err := s.reader.ReadPage(ctx, runID, ledger, cursor, s.pageSize)
		if err != nil {
			return total, fmt.Errorf("read %s result page: %w", ledger, err)
		}
		if len(page.Items) > s.pageSize {
			return total, fmt.Errorf("%w: repository returned more than requested page size", ErrInvalidReportSource)
		}
		for _, item := range page.Items {
			if !json.Valid(item) {
				return total, fmt.Errorf("%w: repository returned invalid JSON row", ErrInvalidReportSource)
			}
			if total >= s.maxRows {
				return total, ErrReportRowLimit
			}
			if err := write(item); err != nil {
				return total, fmt.Errorf("write %s export row: %w", ledger, err)
			}
			total++
		}
		if page.NextCursor == "" {
			return total, nil
		}
		if page.NextCursor == cursor || len(page.Items) == 0 {
			return total, fmt.Errorf("%w: pagination cursor did not advance", ErrInvalidReportSource)
		}
		cursor = page.NextCursor
	}
}

// ReadAndValidateSummary verifies that the persisted result exists and fits the export row bound.
func (s *ReportSource) ReadAndValidateSummary(ctx context.Context, runID string) (database.BacktestResultSummary, error) {
	if s == nil || s.reader == nil || runID == "" {
		return database.BacktestResultSummary{}, fmt.Errorf("%w: initialized source and run ID are required", ErrInvalidReportSource)
	}
	summary, err := s.reader.ReadSummary(ctx, runID)
	if err != nil {
		return database.BacktestResultSummary{}, fmt.Errorf("read persisted result summary: %w", err)
	}
	if err := s.ValidateSummary(summary); err != nil {
		return database.BacktestResultSummary{}, err
	}
	if summary.RunID != runID {
		return database.BacktestResultSummary{}, fmt.Errorf("%w: summary run ID mismatch", ErrInvalidReportSource)
	}
	return summary, nil
}

// ValidateSummary enforces the aggregate export bound before opening ledgers.
func (s *ReportSource) ValidateSummary(summary database.BacktestResultSummary) error {
	if s == nil || summary.RunID == "" || summary.ResultSchemaVersion <= 0 || summary.TradeCount < 0 || summary.EquityPointCount < 1 || !json.Valid(summary.Metrics) {
		return fmt.Errorf("%w: incomplete persisted result summary", ErrInvalidReportSource)
	}
	if summary.TradeCount > s.maxRows || summary.EquityPointCount > s.maxRows-summary.TradeCount {
		return ErrReportRowLimit
	}
	return nil
}
