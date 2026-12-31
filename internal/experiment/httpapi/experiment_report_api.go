package httpapi

import (
	"net/http"
	"strings"
)

// NewExperimentReportAPI dispatches experiment report and assembly paths to their
// dedicated handlers without registering overlapping ServeMux patterns.
// comparisonReports optionally supplies JSON, XLSX, assembly, validation submission,
// and sensitivity candidate dispatch handlers, in that order.
func NewExperimentReportAPI(finalTestReport, walkForwardWindowReport, walkForwardScheduleReport http.Handler, comparisonReports ...http.Handler) http.Handler {
	var comparisonReport, comparisonXLSXReport, comparisonAssembly, validationSubmission, sensitivityDispatch, validationReport http.Handler
	if len(comparisonReports) > 0 {
		comparisonReport = comparisonReports[0]
	}
	if len(comparisonReports) > 1 {
		comparisonXLSXReport = comparisonReports[1]
	}
	if len(comparisonReports) > 2 {
		comparisonAssembly = comparisonReports[2]
	}
	if len(comparisonReports) > 3 {
		validationSubmission = comparisonReports[3]
	}
	if len(comparisonReports) > 4 {
		sensitivityDispatch = comparisonReports[4]
	}
	if len(comparisonReports) > 5 {
		validationReport = comparisonReports[5]
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/parameter-sensitivity/") {
			if sensitivityDispatch == nil {
				writeJSON(w, http.StatusServiceUnavailable, apiError{Error: "sensitivity_candidate_dispatch_unavailable"})
				return
			}
			sensitivityDispatch.ServeHTTP(w, r)
			return
		}
		if strings.Contains(r.URL.Path, "/validation-protocols") {
			if strings.HasSuffix(r.URL.Path, "/report") || strings.HasSuffix(r.URL.Path, "/report/assemble") {
				if validationReport == nil {
					writeJSON(w, http.StatusServiceUnavailable, apiError{Error: "validation_report_unavailable"})
					return
				}
				validationReport.ServeHTTP(w, r)
				return
			}
			if validationSubmission == nil {
				writeJSON(w, http.StatusServiceUnavailable, apiError{Error: "validation_submission_unavailable"})
				return
			}
			validationSubmission.ServeHTTP(w, r)
			return
		}
		if strings.HasSuffix(r.URL.Path, "/comparisons/assemble") {
			if comparisonAssembly == nil {
				writeJSON(w, http.StatusServiceUnavailable, apiError{Error: "research_comparison_assembly_unavailable"})
				return
			}
			comparisonAssembly.ServeHTTP(w, r)
			return
		}
		if strings.Contains(r.URL.Path, "/comparisons/") {
			if strings.HasSuffix(r.URL.Path, "/report.xlsx") {
				if comparisonXLSXReport == nil {
					writeJSON(w, http.StatusServiceUnavailable, apiError{Error: "research_comparison_export_unavailable"})
					return
				}
				comparisonXLSXReport.ServeHTTP(w, r)
				return
			}
			if comparisonReport == nil {
				writeJSON(w, http.StatusServiceUnavailable, apiError{Error: "research_comparison_report_unavailable"})
				return
			}
			comparisonReport.ServeHTTP(w, r)
			return
		}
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
