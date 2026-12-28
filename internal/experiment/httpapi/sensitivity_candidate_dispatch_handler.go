package httpapi

import (
	"context"
	"encoding/hex"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	app "github.com/Fatih918/crypto-tools/internal/application/experiment"
	"github.com/Fatih918/crypto-tools/internal/jobs"
	"github.com/Fatih918/crypto-tools/internal/platform/database"
	domain "github.com/Fatih918/crypto-tools/internal/experiment"
)

type sensitivityCandidateSubmitter interface {
	Submit(context.Context, app.SensitivityCandidateDispatchRequest) (app.SensitivityCandidateDispatch, error)
}

type SensitivityCandidateDispatchHandler struct {
	service sensitivityCandidateSubmitter
}

func NewSensitivityCandidateDispatchHandler(service sensitivityCandidateSubmitter) http.Handler {
	return &SensitivityCandidateDispatchHandler{service: service}
}

type submitSensitivityCandidateRequest struct {
	MaxAttempts int `json:"max_attempts,omitempty"`
}

type submitSensitivityCandidateResponse struct {
	ExperimentID           string `json:"experiment_id"`
	SensitivityFingerprint string `json:"sensitivity_fingerprint"`
	CandidateID            string `json:"candidate_id"`
	ExecutionID            string `json:"execution_id"`
	ManifestFingerprint    string `json:"manifest_fingerprint"`
	InputFingerprint       string `json:"input_fingerprint"`
	QueueJobID             string `json:"queue_job_id"`
	QueueStatus            string `json:"queue_status"`
	AttemptNumber          int    `json:"attempt_number"`
	Created                bool   `json:"created"`
}

// SensitivityCandidateDispatchHandler accepts only a candidate reference and
// bounded retry count. The service reconstructs the M13 input from immutable
// persisted artifacts; callers cannot submit parameters, ranges, or metrics.
func (h *SensitivityCandidateDispatchHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	const prefix = "/api/v1/experiments/"
	remainder := strings.TrimPrefix(r.URL.Path, prefix)
	parts := strings.Split(remainder, "/")
	if remainder == r.URL.Path || len(parts) != 6 || !canonicalUUID(parts[0]) ||
		parts[1] != "parameter-sensitivity" || !canonicalFingerprint(parts[2]) ||
		parts[3] != "candidates" || !canonicalSensitivityCandidateID(parts[4]) || parts[5] != "dispatch" {
		writeJSON(w, http.StatusNotFound, apiError{Error: "not_found"})
		return
	}
	if h == nil || h.service == nil {
		writeJSON(w, http.StatusServiceUnavailable, apiError{Error: "sensitivity_candidate_dispatch_unavailable"})
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeJSON(w, http.StatusMethodNotAllowed, apiError{Error: "method_not_allowed"})
		return
	}
	if r.URL.RawQuery != "" {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "unexpected_query_parameters"})
		return
	}
	var body submitSensitivityCandidateRequest
	if !decodeStrictJSON(w, r, 8*1024, &body) || body.MaxAttempts < 0 || body.MaxAttempts > 100 {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid_sensitivity_candidate_request"})
		return
	}
	result, err := h.service.Submit(r.Context(), app.SensitivityCandidateDispatchRequest{
		ExperimentID: parts[0], SensitivityFingerprint: parts[2], CandidateID: parts[4],
		CreatedAt: time.Now().UTC(), MaxAttempts: body.MaxAttempts,
	})
	if err != nil {
		switch {
		case errors.Is(err, database.ErrExperimentNotFound),
			errors.Is(err, database.ErrSensitivityPlanNotFound):
			writeJSON(w, http.StatusNotFound, apiError{Error: "sensitivity_candidate_source_not_found"})
		case errors.Is(err, app.ErrInvalidSensitivityDispatch),
			errors.Is(err, domain.ErrInvalidExperiment):
			writeJSON(w, http.StatusUnprocessableEntity, apiError{Error: "sensitivity_candidate_rejected"})
		case errors.Is(err, jobs.ErrQueueFull):
			writeJSON(w, http.StatusTooManyRequests, apiError{Error: "sensitivity_candidate_queue_full"})
		default:
			writeJSON(w, http.StatusServiceUnavailable, apiError{Error: "sensitivity_candidate_dispatch_failed"})
		}
		return
	}
	status := http.StatusOK
	if result.Created {
		status = http.StatusAccepted
	}
	w.Header().Set("Cache-Control", "private, no-store")
	writeJSON(w, status, submitSensitivityCandidateResponse{
		ExperimentID: parts[0], SensitivityFingerprint: parts[2], CandidateID: parts[4],
		ExecutionID: result.Manifest.ExecutionID, ManifestFingerprint: result.Manifest.Fingerprint,
		InputFingerprint: result.Manifest.InputFingerprint, QueueJobID: result.Job.ID,
		QueueStatus: result.Job.Status, AttemptNumber: result.Attempt, Created: result.Created,
	})
}

func canonicalSensitivityCandidateID(value string) bool {
	const prefix = "sensitivity_"
	if len(value) != len(prefix)+32 || !strings.HasPrefix(value, prefix) {
		return false
	}
	decoded, err := hex.DecodeString(strings.TrimPrefix(value, prefix))
	return err == nil && len(decoded) == 16 && strconv.FormatUint(uint64(len(decoded)), 10) == "16"
}
