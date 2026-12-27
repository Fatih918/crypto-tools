package httpapi

import (
	"net/http"
	"strings"
)

// NewExperimentReportAPI dispatches experiment report paths to their dedicated
// read-only handlers without registering overlapping ServeMux patterns.
func NewExperimentReportAPI(finalTestReport, walkForwardWindowReport, walkForwardScheduleReport http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/walk-forward-schedules/") {
			if walkForwardScheduleReport == nil {
				writeJSON(w, http.StatusServiceUnavailable, apiError{Error: "walk_forward_schedule_report_unavailable"})
				return
			}
			walkForwardScheduleReport.ServeHTTP(w, r)
			return
		}
		if strings.Contains(r.URL.Path, "/walk-forward-windows/") {
			if walkForwardWindowReport == nil {
				writeJSON(w, http.StatusServiceUnavailable, apiError{Error: "walk_forward_report_unavailable"})
				return
			}
			walkForwardWindowReport.ServeHTTP(w, r)
			return
		}
		if finalTestReport == nil {
			writeJSON(w, http.StatusServiceUnavailable, apiError{Error: "final_test_report_unavailable"})
			return
		}
		finalTestReport.ServeHTTP(w, r)
	})
}
