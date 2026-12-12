package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Fatih918/crypto-tools/internal/platform/database"
)

type resultReaderStub struct {
	summary    database.BacktestResultSummary
	page       database.BacktestResultPage
	summaryErr error
	ledger     string
	limit      int
}

func (s *resultReaderStub) ReadSummary(context.Context, string) (database.BacktestResultSummary, error) {
	return s.summary, s.summaryErr
}

func (s *resultReaderStub) ReadPage(_ context.Context, _, ledger, _ string, limit int) (database.BacktestResultPage, error) {
	s.ledger = ledger
	s.limit = limit
	return s.page, nil
}

func TestResultsHandlerBoundedPage(t *testing.T) {
	stub := &resultReaderStub{
		page: database.BacktestResultPage{
			Items: []json.RawMessage{json.RawMessage(`{"trade_id":"t1"}`)},
			Limit: 1,
		},
	}
	handler := NewBacktestResultsHandler(stub)
	request := httptest.NewRequest(http.MethodGet, "/api/v1/backtests/54000000-0000-4000-8000-000000000001/results/trades?limit=1", nil)
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK || stub.ledger != "trades" || stub.limit != 1 {
		t.Fatalf("status=%d ledger=%s limit=%d", recorder.Code, stub.ledger, stub.limit)
	}
}

func TestResultsHandlerRejectsBadPagination(t *testing.T) {
	handler := NewBacktestResultsHandler(&resultReaderStub{})
	for _, url := range []string{
		"/api/v1/backtests/54000000-0000-4000-8000-000000000001/results/trades?limit=101",
		"/api/v1/backtests/54000000-0000-4000-8000-000000000001/results/trades?offset=4",
	} {
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, url, nil))
		if recorder.Code != http.StatusBadRequest {
			t.Fatalf("%s status=%d body=%s", url, recorder.Code, recorder.Body.String())
		}
	}
}

func TestResultsHandlerMissingResult(t *testing.T) {
	stub := &resultReaderStub{summaryErr: database.ErrBacktestResultNotFound}
	handler := NewBacktestResultsHandler(stub)
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/api/v1/backtests/54000000-0000-4000-8000-000000000001/results", nil)
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusNotFound || !strings.Contains(recorder.Body.String(), "backtest_result_not_found") {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
}
