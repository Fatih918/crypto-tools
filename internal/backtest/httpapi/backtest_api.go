package httpapi

import (
	"net/http"
	"strings"
)

// NewBacktestAPI composes run lifecycle, bounded result, export, and market-regime report resources.
func NewBacktestAPI(runs, results http.Handler, exportHandlers ...http.Handler) http.Handler {
	var downloads, exports, marketRegimeReport http.Handler
	if len(exportHandlers) > 0 {
		downloads = exportHandlers[0]
	}
	if len(exportHandlers) > 1 {
		exports = exportHandlers[1]
	}
	if len(exportHandlers) > 2 {
		marketRegimeReport = exportHandlers[2]
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/market-regimes/") {
			if marketRegimeReport == nil {
				writeBacktestJSON(w, http.StatusServiceUnavailable, backtestAPIError{Error: "market_regime_report_unavailable"})
				return
			}
			marketRegimeReport.ServeHTTP(w, r)
			return
		}
		if strings.Contains(r.URL.Path, "/exports/") && strings.HasSuffix(r.URL.Path, "/download") {
			if downloads == nil {
				writeBacktestJSON(w, http.StatusServiceUnavailable, backtestAPIError{Error: "backtest_export_download_unavailable"})
				return
			}
			downloads.ServeHTTP(w, r)
			return
		}
		if strings.Contains(r.URL.Path, "/exports") {
			if exports == nil {
				writeBacktestJSON(w, http.StatusServiceUnavailable, backtestAPIError{Error: "backtest_export_api_unavailable"})
				return
			}
			exports.ServeHTTP(w, r)
			return
		}
		if strings.Contains(r.URL.Path, "/results") {
			if results == nil {
				writeBacktestJSON(w, http.StatusServiceUnavailable, backtestAPIError{Error: "backtest_result_read_unavailable"})
				return
			}
			results.ServeHTTP(w, r)
			return
		}
		if runs == nil {
			writeBacktestJSON(w, http.StatusServiceUnavailable, backtestAPIError{Error: "backtest_read_unavailable"})
			return
		}
		runs.ServeHTTP(w, r)
	})
}
