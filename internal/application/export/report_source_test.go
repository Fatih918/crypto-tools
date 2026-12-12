package export

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/Fatih918/crypto-tools/internal/platform/database"
)

type fakeReader struct {
	pages map[string][]database.BacktestResultPage
	calls int
}

func (f *fakeReader) ReadSummary(context.Context, string) (database.BacktestResultSummary, error) {
	return database.BacktestResultSummary{}, nil
}

func (f *fakeReader) ReadPage(_ context.Context, _, ledger, cursor string, limit int) (database.BacktestResultPage, error) {
	f.calls++
	pages := f.pages[ledger]
	index := 0
	if cursor != "" {
		index = 1
	}
	if index >= len(pages) {
		return database.BacktestResultPage{}, nil
	}
	page := pages[index]
	if len(page.Items) > limit {
		return page, nil
	}
	return page, nil
}

func TestReportSourceStreamsBoundedPagesInOrder(t *testing.T) {
	reader := &fakeReader{pages: map[string][]database.BacktestResultPage{
		TradeLedger: {
			{Items: []json.RawMessage{json.RawMessage(`{"trade_id":"a"}`)}, NextCursor: "next"},
			{Items: []json.RawMessage{json.RawMessage(`{"trade_id":"b"}`)}},
		},
	}}
	source, err := NewReportSource(reader, 2, 10)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	count, err := source.StreamLedger(context.Background(), "run-1", TradeLedger, func(row json.RawMessage) error {
		var value struct {
			ID string `json:"trade_id"`
		}
		if err := json.Unmarshal(row, &value); err != nil {
			return err
		}
		got = append(got, value.ID)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if count != 2 || len(got) != 2 || got[0] != "a" || got[1] != "b" {
		t.Fatalf("count=%d rows=%v", count, got)
	}
}

func TestReportSourceRejectsCursorStallAndInvalidRows(t *testing.T) {
	t.Run("invalid row", func(t *testing.T) {
		reader := &fakeReader{pages: map[string][]database.BacktestResultPage{
			TradeLedger: {{Items: []json.RawMessage{json.RawMessage(`{`)}}},
		}}
		source, _ := NewReportSource(reader, 2, 10)
		_, err := source.StreamLedger(context.Background(), "run-1", TradeLedger, func(json.RawMessage) error { return nil })
		if !errors.Is(err, ErrInvalidReportSource) {
			t.Fatalf("error=%v", err)
		}
	})
	t.Run("stalled cursor", func(t *testing.T) {
		reader := &fakeReader{pages: map[string][]database.BacktestResultPage{
			TradeLedger: {
				{Items: []json.RawMessage{json.RawMessage(`{}`)}, NextCursor: "same"},
				{Items: []json.RawMessage{json.RawMessage(`{}`)}, NextCursor: "same"},
			},
		}}
		source, _ := NewReportSource(reader, 2, 10)
		_, err := source.StreamLedger(context.Background(), "run-1", TradeLedger, func(json.RawMessage) error { return nil })
		if !errors.Is(err, ErrInvalidReportSource) {
			t.Fatalf("error=%v", err)
		}
	})
}

func TestReportSourceEnforcesAggregateRowLimit(t *testing.T) {
	source, _ := NewReportSource(&fakeReader{}, 2, 3)
	err := source.ValidateSummary(database.BacktestResultSummary{
		RunID: "run-1", ResultSchemaVersion: 1, TradeCount: 2,
		EquityPointCount: 2, Metrics: json.RawMessage(`{}`),
	})
	if !errors.Is(err, ErrReportRowLimit) {
		t.Fatalf("error=%v", err)
	}
}
