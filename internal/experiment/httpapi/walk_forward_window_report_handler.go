package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/Fatih918/crypto-tools/internal/platform/database"
)

type walkForwardEvidenceReader interface {
	Get(context.Context, string) (database.WalkForwardWindowTestEvidenceArtifact, error)
}

// WalkForwardWindowReportHandler exposes one completed window's immutable
// evidence. It never reruns M13 or recomputes persisted metrics.
type WalkForwardWindowReportHandler struct {
	evidence walkForwardEvidenceReader
}

func NewWalkForwardWindowReportHandler(reader walkForwardEvidenceReader) http.Handler {
	return &WalkForwardWindowReportHandler{evidence: reader}
}

type walkForwardWindowReportResponse struct {
	ExperimentID         string          `json:"experiment_id"`
	ScheduleFingerprint  string          `json:"schedule_fingerprint"`
	ExecutionID          string          `json:"window_test_execution_id"`
	WindowID             string          `json:"window_id"`
	SelectionFingerprint string          `json:"selection_fingerprint"`
	BacktestRunID        string          `json:"backtest_run_id"`
	InputFingerprint     string          `json:"input_fingerprint"`
	ResultFingerprint    string          `json:"result_fingerprint"`
	SchemaVersion        int             `json:"evidence_schema_version"`
	EvidenceSHA256       string          `json:"evidence_sha256"`
	Report               json.RawMessage `json:"report"`
}

func (h *WalkForwardWindowReportHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	const prefix = "/api/v1/experiments/"
	remainder := strings.TrimPrefix(r.URL.Path, prefix)
	parts := strings.Split(remainder, "/")
	if remainder == r.URL.Path || len(parts) != 5 || parts[1] != "walk-forward-windows" ||
		parts[4] != "report" || !canonicalUUID(parts[0]) ||
		!canonicalFingerprint(parts[2]) || !canonicalFingerprint(parts[3]) {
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
	if h == nil || h.evidence == nil {
		writeJSON(w, http.StatusServiceUnavailable, apiError{Error: "walk_forward_report_unavailable"})
		return
	}
	artifact, err := h.evidence.Get(r.Context(), parts[3])
	if err != nil {
		if errors.Is(err, database.ErrWalkForwardWindowTestEvidenceNotFound) {
			writeJSON(w, http.StatusNotFound, apiError{Error: "walk_forward_report_not_found"})
			return
		}
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "walk_forward_report_integrity_or_read_failure"})
		return
	}
	if artifact.ExperimentID != parts[0] || artifact.ScheduleFingerprint != parts[2] ||
		artifact.ExecutionID != parts[3] {
		writeJSON(w, http.StatusNotFound, apiError{Error: "walk_forward_report_not_found"})
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	writeJSON(w, http.StatusOK, walkForwardWindowReportResponse{
		ExperimentID: artifact.ExperimentID, ScheduleFingerprint: artifact.ScheduleFingerprint,
		ExecutionID: artifact.ExecutionID, WindowID: artifact.WindowID,
		SelectionFingerprint: artifact.SelectionFingerprint, BacktestRunID: artifact.BacktestRunID,
		InputFingerprint: artifact.InputFingerprint, ResultFingerprint: artifact.ResultFingerprint,
		SchemaVersion: artifact.SchemaVersion, EvidenceSHA256: artifact.SHA256,
		Report: artifact.Payload,
	})
}
