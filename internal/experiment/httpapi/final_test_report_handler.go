package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/Fatih918/crypto-tools/internal/platform/database"
)

type evidenceReader interface {
	Get(ctx context.Context, executionID string) (database.TestPartitionEvidenceArtifact, error)
}

// FinalTestReportHandler exposes the integrity-verified immutable evidence
// manifest as a read-only report resource. It never reruns the strategy.
type FinalTestReportHandler struct {
	evidence evidenceReader
}

func NewFinalTestReportHandler(reader evidenceReader) http.Handler {
	return &FinalTestReportHandler{evidence: reader}
}

type finalTestReportResponse struct {
	ExperimentID        string          `json:"experiment_id"`
	ExecutionID         string          `json:"test_partition_execution_id"`
	BacktestRunID       string          `json:"backtest_run_id"`
	ArtifactFingerprint string          `json:"artifact_fingerprint"`
	InputFingerprint    string          `json:"input_fingerprint"`
	ResultFingerprint   string          `json:"result_fingerprint"`
	SchemaVersion       int             `json:"evidence_schema_version"`
	EvidenceSHA256      string          `json:"evidence_sha256"`
	CreatedAt           string          `json:"created_at"`
	Report              json.RawMessage `json:"report"`
}

type apiError struct {
	Error string `json:"error"`
}

func (h *FinalTestReportHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	const prefix = "/api/v1/experiments/"
	parts := strings.Split(strings.TrimPrefix(r.URL.Path, prefix), "/")
	if strings.TrimPrefix(r.URL.Path, prefix) == r.URL.Path ||
		len(parts) != 4 || parts[1] != "test-partitions" || parts[3] != "report" ||
		!canonicalUUID(parts[0]) || !canonicalFingerprint(parts[2]) {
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
		writeJSON(w, http.StatusServiceUnavailable, apiError{Error: "final_test_report_unavailable"})
		return
	}
	artifact, err := h.evidence.Get(r.Context(), parts[2])
	if err != nil {
		if errors.Is(err, database.ErrTestPartitionEvidenceNotFound) {
			writeJSON(w, http.StatusNotFound, apiError{Error: "final_test_report_not_found"})
			return
		}
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "final_test_report_integrity_or_read_failure"})
		return
	}
	if artifact.ExperimentID != parts[0] {
		writeJSON(w, http.StatusNotFound, apiError{Error: "final_test_report_not_found"})
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	writeJSON(w, http.StatusOK, finalTestReportResponse{
		ExperimentID: artifact.ExperimentID, ExecutionID: artifact.ExecutionID,
		BacktestRunID: artifact.BacktestRunID, ArtifactFingerprint: artifact.ArtifactFingerprint,
		InputFingerprint: artifact.InputFingerprint, ResultFingerprint: artifact.ResultFingerprint,
		SchemaVersion: artifact.SchemaVersion, EvidenceSHA256: artifact.SHA256,
		CreatedAt: artifact.CreatedAt.Format(time.RFC3339Nano), Report: artifact.Payload,
	})
}

func canonicalUUID(value string) bool {
	if len(value) != 36 {
		return false
	}
	for i, r := range value {
		switch i {
		case 8, 13, 18, 23:
			if r != '-' {
				return false
			}
		default:
			if !(r >= '0' && r <= '9' || r >= 'a' && r <= 'f') {
				return false
			}
		}
	}
	return true
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func canonicalFingerprint(value string) bool {
	if len(value) != 64 {
		return false
	}
	for _, r := range value {
		if !(r >= '0' && r <= '9' || r >= 'a' && r <= 'f') {
			return false
		}
	}
	return true
}
