package httpapi

import (
	"net/http"
	"strings"
)

// NewBacktestAPI composes run lifecycle, bounded result, and export-download routes.
func NewBacktestAPI(runs, results http.Handler, exportDownloads ...http.Handler) http.Handler {
	var downloads http.Handler
	if len(exportDownloads) > 0 {
		downloads = exportDownloads[0]
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/exports/") {
			if downloads == nil {
				writeBacktestJSON(w, http.StatusServiceUnavailable, backtestAPIError{Error: "backtest_export_download_unavailable"})
				return
			}
			downloads.ServeHTTP(w, r)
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
