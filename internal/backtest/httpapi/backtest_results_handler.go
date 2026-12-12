package httpapi

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/Fatih918/crypto-tools/internal/platform/database"
)

type backtestResultReader interface {
	ReadSummary(context.Context, string) (database.BacktestResultSummary, error)
	ReadPage(context.Context, string, string, string, int) (database.BacktestResultPage, error)
}

type backtestResultsHandler struct {
	reader backtestResultReader
}

func NewBacktestResultsHandler(reader backtestResultReader) http.Handler {
	return &backtestResultsHandler{reader: reader}
}

func (h *backtestResultsHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	const prefix = "/api/v1/backtests/"
	parts := strings.Split(strings.TrimPrefix(r.URL.Path, prefix), "/")
	if len(parts) < 2 || parts[0] == "" || parts[1] != "results" {
		writeBacktestJSON(w, http.StatusNotFound, backtestAPIError{Error: "not_found"})
		return
	}
	runID := parts[0]
	if !canonicalRunID.MatchString(runID) {
		writeBacktestJSON(w, http.StatusBadRequest, backtestAPIError{Error: "invalid_backtest_run_id"})
		return
	}
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		writeBacktestJSON(w, http.StatusMethodNotAllowed, backtestAPIError{Error: "method_not_allowed"})
		return
	}
	if h == nil || h.reader == nil {
		writeBacktestJSON(w, http.StatusServiceUnavailable, backtestAPIError{Error: "backtest_result_read_unavailable"})
		return
	}
	if len(parts) == 2 {
		if r.URL.RawQuery != "" {
			writeBacktestJSON(w, http.StatusBadRequest, backtestAPIError{Error: "unexpected_query_parameters"})
			return
		}
		summary, err := h.reader.ReadSummary(r.Context(), runID)
		if err != nil {
			writeResultError(w, err)
			return
		}
		writeBacktestJSON(w, http.StatusOK, map[string]any{"data": summary})
		return
	}
	if len(parts) != 3 {
		writeBacktestJSON(w, http.StatusNotFound, backtestAPIError{Error: "not_found"})
		return
	}
	ledger := parts[2]
	switch ledger {
	case "trades", "equity", "carry", "rejections":
	default:
		writeBacktestJSON(w, http.StatusNotFound, backtestAPIError{Error: "not_found"})
		return
	}
	query := r.URL.Query()
	for key := range query {
		if key != "limit" && key != "cursor" {
			writeBacktestJSON(w, http.StatusBadRequest, backtestAPIError{Error: "unexpected_query_parameters"})
			return
		}
	}
	limit := 0
	if raw := query.Get("limit"); raw != "" {
		value, err := strconv.Atoi(raw)
		if err != nil || value < 1 || value > database.MaxBacktestResultPageSize {
			writeBacktestJSON(w, http.StatusBadRequest, backtestAPIError{Error: "invalid_page_limit"})
			return
		}
		limit = value
	}
	cursor := query.Get("cursor")
	if len(cursor) > 512 {
		writeBacktestJSON(w, http.StatusBadRequest, backtestAPIError{Error: "invalid_result_pagination"})
		return
	}
	page, err := h.reader.ReadPage(r.Context(), runID, ledger, cursor, limit)
	if err != nil {
		writeResultError(w, err)
		return
	}
	writeBacktestJSON(w, http.StatusOK, map[string]any{"data": page})
}

func writeResultError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, database.ErrBacktestResultNotFound):
		writeBacktestJSON(w, http.StatusNotFound, backtestAPIError{Error: "backtest_result_not_found"})
	case errors.Is(err, database.ErrInvalidBacktestResult):
		writeBacktestJSON(w, http.StatusBadRequest, backtestAPIError{Error: "invalid_result_pagination"})
	default:
		writeBacktestJSON(w, http.StatusInternalServerError, backtestAPIError{Error: "backtest_result_read_failed"})
	}
}
