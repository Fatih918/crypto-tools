package httpapi

import (
	"net/http"
	"strings"
)

// NewBacktestAPI composes run lifecycle and bounded result routes.
func NewBacktestAPI(runs, results http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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
