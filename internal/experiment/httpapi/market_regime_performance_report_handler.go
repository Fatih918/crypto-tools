package httpapi

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/Fatih918/crypto-tools/internal/experiment"
	"github.com/Fatih918/crypto-tools/internal/platform/database"
)

type marketRegimePerformanceReportReader interface {
	Get(context.Context, string, string) (experiment.MarketRegimePerformanceReport, error)
}

// MarketRegimePerformanceReportHandler exposes a deterministic report assembled
// from integrity-verified backtest results and immutable regime artifacts.
type MarketRegimePerformanceReportHandler struct {
	reader marketRegimePerformanceReportReader
}

func NewMarketRegimePerformanceReportHandler(reader marketRegimePerformanceReportReader) http.Handler {
	return &MarketRegimePerformanceReportHandler{reader: reader}
}

func (h *MarketRegimePerformanceReportHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	const prefix = "/api/v1/backtests/"
	remainder := strings.TrimPrefix(r.URL.Path, prefix)
	parts := strings.Split(remainder, "/")
	if remainder == r.URL.Path || len(parts) != 4 || parts[1] != "market-regimes" ||
		parts[3] != "report" || !canonicalUUID(parts[0]) || !canonicalFingerprint(parts[2]) {
		writeJSON(w, http.StatusNotFound, apiError{Error: "not_found"})
		return
	}
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		writeJSON(w, http.StatusMethodNotAllowed, apiError{Error: "method_not_allowed"})
		return
	}
	if r.URL.RawQuery != "" {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "unexpected_query_parameters"})
		return
	}
	if h == nil || h.reader == nil {
		writeJSON(w, http.StatusServiceUnavailable, apiError{Error: "market_regime_report_unavailable"})
		return
	}
	report, err := h.reader.Get(r.Context(), parts[0], parts[2])
	if err != nil {
		switch {
		case errors.Is(err, database.ErrBacktestRunNotFound), errors.Is(err, database.ErrBacktestResultNotFound):
			writeJSON(w, http.StatusNotFound, apiError{Error: "market_regime_report_source_not_found"})
		case errors.Is(err, database.ErrInvalidBacktestRun),
			errors.Is(err, database.ErrInvalidBacktestResult),
			errors.Is(err, database.ErrInvalidMarketRegimeArtifact),
			errors.Is(err, experiment.ErrInvalidExperiment):
			writeJSON(w, http.StatusInternalServerError, apiError{Error: "market_regime_report_integrity_failure"})
		default:
			writeJSON(w, http.StatusServiceUnavailable, apiError{Error: "market_regime_report_unavailable"})
		}
		return
	}
	if err := report.Validate(); err != nil {
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "market_regime_report_integrity_failure"})
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	writeJSON(w, http.StatusOK, report)
}
