// Package export assembles bounded, persisted backtest result rows for XLSX generation.
package export

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
)

var (
	ErrInvalidReportSource = errors.New("invalid backtest export report source")
	ErrReportRowLimit      = errors.New("backtest export report row limit exceeded")
)

const (
	TradeLedger = "trades"
	EquityLedger = "equity"
)

type ResultSummary struct {
	RunID             string
	ResultFingerprint string
	ResultSchema      int
	TradeCount        int64
	EquityCount       int64
	Metrics           json.RawMessage
}

type ResultPage struct {
	Items      []json.RawMessage
	NextCursor string
}

type ResultReader interface {
	ReadSummary(context.Context, string) (ResultSummary, error)
	ReadPage(context.Context, string, string, string, int) (ResultPage, error)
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

// ValidateSummary enforces the aggregate export bound before opening ledgers.
func (s *ReportSource) ValidateSummary(summary ResultSummary) error {
	if s == nil || summary.RunID == "" || summary.ResultSchema <= 0 || summary.TradeCount < 0 || summary.EquityCount < 1 || !json.Valid(summary.Metrics) {
		return fmt.Errorf("%w: incomplete persisted result summary", ErrInvalidReportSource)
	}
	if summary.TradeCount > s.maxRows || summary.EquityCount > s.maxRows-summary.TradeCount {
		return ErrReportRowLimit
	}
	return nil
}
