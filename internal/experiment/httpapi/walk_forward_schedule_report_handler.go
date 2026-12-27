package httpapi

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/Fatih918/crypto-tools/internal/experiment"
	"github.com/Fatih918/crypto-tools/internal/platform/database"
)

type walkForwardScheduleReconciliationReader interface {
	Get(context.Context, string, string) (experiment.WalkForwardScheduleReconciliation, error)
}

// WalkForwardScheduleReportHandler serves the persisted schedule reconciliation
// read model. It never performs execution or recomputes M13 results.
type WalkForwardScheduleReportHandler struct {
	reader walkForwardScheduleReconciliationReader
}

func NewWalkForwardScheduleReportHandler(reader walkForwardScheduleReconciliationReader) http.Handler {
	return &WalkForwardScheduleReportHandler{reader: reader}
}

func (h *WalkForwardScheduleReportHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	const prefix = "/api/v1/experiments/"
	remainder := strings.TrimPrefix(r.URL.Path, prefix)
	parts := strings.Split(remainder, "/")
	if remainder == r.URL.Path || len(parts) != 4 || parts[1] != "walk-forward-schedules" ||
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
		writeJSON(w, http.StatusServiceUnavailable, apiError{Error: "walk_forward_schedule_report_unavailable"})
		return
	}
	result, err := h.reader.Get(r.Context(), parts[0], parts[2])
	if err != nil {
		if errors.Is(err, database.ErrWalkForwardScheduleNotFound) {
			writeJSON(w, http.StatusNotFound, apiError{Error: "walk_forward_schedule_report_not_found"})
			return
		}
		if errors.Is(err, database.ErrInvalidExperimentRecord) {
			writeJSON(w, http.StatusInternalServerError, apiError{Error: "walk_forward_schedule_report_integrity_failure"})
			return
		}
		writeJSON(w, http.StatusServiceUnavailable, apiError{Error: "walk_forward_schedule_report_unavailable"})
		return
	}
	if result.ExperimentID != parts[0] || result.ScheduleFingerprint != parts[2] {
		writeJSON(w, http.StatusNotFound, apiError{Error: "walk_forward_schedule_report_not_found"})
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	writeJSON(w, http.StatusOK, result)
}
