package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	app "github.com/Fatih918/crypto-tools/internal/application/experiment"
	domain "github.com/Fatih918/crypto-tools/internal/experiment"
	"github.com/Fatih918/crypto-tools/internal/jobs"
	"github.com/Fatih918/crypto-tools/internal/platform/database"
)

type validationProtocolSubmitter interface {
	CreateProtocol(context.Context, app.ValidationProtocolCreateRequest) (domain.ValidationProtocol, bool, error)
	CreateManifest(context.Context, app.ValidationManifestCreateRequest) (domain.ValidationEvaluationManifest, bool, error)
	SubmitEvaluation(context.Context, app.ValidationEvaluationSubmissionRequest) (app.ValidationEvaluationSubmission, error)
}

type ValidationSubmissionHandler struct {
	service validationProtocolSubmitter
}

func NewValidationSubmissionHandler(service validationProtocolSubmitter) http.Handler {
	return &ValidationSubmissionHandler{service: service}
}

type createValidationProtocolRequest struct {
	Development domain.EvaluationWindow              `json:"development"`
	Validation  domain.EvaluationWindow              `json:"validation"`
	WalkForward []domain.WalkForwardEvaluationWindow `json:"walk_forward"`
	FinalTest   domain.EvaluationWindow              `json:"final_test"`
}

type createValidationProtocolResponse struct {
	ExperimentID         string                               `json:"experiment_id"`
	SchemaVersion        int                                  `json:"schema_version"`
	Version              string                               `json:"version"`
	BaseInputFingerprint string                               `json:"base_input_fingerprint"`
	Development          domain.EvaluationWindow              `json:"development"`
	Validation           domain.EvaluationWindow              `json:"validation"`
	WalkForward          []domain.WalkForwardEvaluationWindow `json:"walk_forward"`
	FinalTest            domain.EvaluationWindow              `json:"final_test"`
	ProtocolFingerprint  string                               `json:"protocol_fingerprint"`
	Created              bool                                 `json:"created"`
}

type createValidationManifestRequest struct {
	Role     domain.ValidationWindowRole `json:"role"`
	WindowID string                      `json:"window_id"`
}

type createValidationManifestResponse struct {
	ExperimentID         string                      `json:"experiment_id"`
	ProtocolFingerprint  string                      `json:"protocol_fingerprint"`
	EvaluationID         string                      `json:"evaluation_id"`
	ManifestFingerprint  string                      `json:"manifest_fingerprint"`
	InputFingerprint     string                      `json:"input_fingerprint"`
	ParameterFingerprint string                      `json:"parameter_fingerprint"`
	Role                 domain.ValidationWindowRole `json:"role"`
	WindowID             string                      `json:"window_id"`
	Created              bool                        `json:"created"`
}

type submitValidationEvaluationRequest struct {
	EvaluationID string `json:"evaluation_id"`
	MaxAttempts  int    `json:"max_attempts,omitempty"`
}

type submitValidationEvaluationResponse struct {
	ExperimentID         string                      `json:"experiment_id"`
	EvaluationID         string                      `json:"evaluation_id"`
	ProtocolFingerprint  string                      `json:"protocol_fingerprint"`
	ManifestFingerprint  string                      `json:"manifest_fingerprint"`
	InputFingerprint     string                      `json:"input_fingerprint"`
	ParameterFingerprint string                      `json:"parameter_fingerprint"`
	Role                 domain.ValidationWindowRole `json:"role"`
	WindowID             string                      `json:"window_id"`
	QueueJobID           string                      `json:"queue_job_id"`
	QueueStatus          string                      `json:"queue_status"`
	AttemptNumber        int                         `json:"attempt_number"`
	Created              bool                        `json:"created"`
}

// ValidationSubmissionHandler exposes strict DTOs. The protocol base input is
// always loaded from the immutable experiment plan; evaluation manifests are
// derived from persisted protocols and never accepted from the client.
func (h *ValidationSubmissionHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	const prefix = "/api/v1/experiments/"
	remainder := strings.TrimPrefix(r.URL.Path, prefix)
	parts := strings.Split(remainder, "/")
	if remainder == r.URL.Path || !canonicalUUID(parts[0]) {
		writeJSON(w, http.StatusNotFound, apiError{Error: "not_found"})
		return
	}
	if h == nil || h.service == nil {
		writeJSON(w, http.StatusServiceUnavailable, apiError{Error: "validation_submission_unavailable"})
		return
	}
	if r.URL.RawQuery != "" {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "unexpected_query_parameters"})
		return
	}

	switch {
	case len(parts) == 2 && parts[1] == "validation-protocols":
		h.createProtocol(w, r, parts[0])
	case len(parts) == 4 && parts[1] == "validation-protocols" && parts[3] == "manifests":
		if !canonicalFingerprint(parts[2]) {
			writeJSON(w, http.StatusNotFound, apiError{Error: "not_found"})
			return
		}
		h.createManifest(w, r, parts[0], parts[2])
	case len(parts) == 4 && parts[1] == "validation-protocols" && parts[3] == "evaluations":
		if !canonicalFingerprint(parts[2]) {
			writeJSON(w, http.StatusNotFound, apiError{Error: "not_found"})
			return
		}
		h.submitEvaluation(w, r, parts[0], parts[2])
	default:
		writeJSON(w, http.StatusNotFound, apiError{Error: "not_found"})
	}
}

func (h *ValidationSubmissionHandler) createProtocol(w http.ResponseWriter, r *http.Request, experimentID string) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeJSON(w, http.StatusMethodNotAllowed, apiError{Error: "method_not_allowed"})
		return
	}
	var body createValidationProtocolRequest
	if !decodeStrictJSON(w, r, 512*1024, &body) {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid_validation_protocol_request"})
		return
	}
	protocol, created, err := h.service.CreateProtocol(r.Context(), app.ValidationProtocolCreateRequest{
		ExperimentID: experimentID, Development: body.Development, Validation: body.Validation,
		WalkForward: body.WalkForward, FinalTest: body.FinalTest,
	})
	if err != nil {
		switch {
		case errors.Is(err, database.ErrExperimentNotFound):
			writeJSON(w, http.StatusNotFound, apiError{Error: "experiment_not_found"})
		case errors.Is(err, database.ErrValidationRecordConflict):
			writeJSON(w, http.StatusConflict, apiError{Error: "validation_protocol_conflict"})
		case errors.Is(err, domain.ErrInvalidExperiment):
			writeJSON(w, http.StatusUnprocessableEntity, apiError{Error: "validation_protocol_rejected"})
		default:
			writeJSON(w, http.StatusInternalServerError, apiError{Error: "validation_protocol_persistence_failed"})
		}
		return
	}
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	w.Header().Set("Cache-Control", "private, no-store")
	writeJSON(w, status, createValidationProtocolResponse{
		ExperimentID: experimentID, SchemaVersion: protocol.SchemaVersion, Version: protocol.Version,
		BaseInputFingerprint: protocol.BaseInputFingerprint, Development: protocol.Development,
		Validation: protocol.Validation, WalkForward: protocol.WalkForward, FinalTest: protocol.FinalTest,
		ProtocolFingerprint: protocol.Fingerprint, Created: created,
	})
}

func (h *ValidationSubmissionHandler) createManifest(w http.ResponseWriter, r *http.Request, experimentID, protocolFingerprint string) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeJSON(w, http.StatusMethodNotAllowed, apiError{Error: "method_not_allowed"})
		return
	}
	var body createValidationManifestRequest
	if !decodeStrictJSON(w, r, 8*1024, &body) {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid_validation_manifest_request"})
		return
	}
	if body.Role == "" || strings.TrimSpace(body.WindowID) != body.WindowID || body.WindowID == "" {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid_validation_manifest_request"})
		return
	}
	manifest, created, err := h.service.CreateManifest(r.Context(), app.ValidationManifestCreateRequest{
		ExperimentID: experimentID, ProtocolFingerprint: protocolFingerprint,
		Role: body.Role, WindowID: body.WindowID,
	})
	if err != nil {
		switch {
		case errors.Is(err, database.ErrValidationProtocolNotFound):
			writeJSON(w, http.StatusNotFound, apiError{Error: "validation_protocol_not_found"})
		case errors.Is(err, database.ErrExperimentNotFound):
			writeJSON(w, http.StatusNotFound, apiError{Error: "experiment_not_found"})
		case errors.Is(err, database.ErrValidationRecordConflict):
			writeJSON(w, http.StatusConflict, apiError{Error: "validation_manifest_conflict"})
		case errors.Is(err, app.ErrValidationEvaluationAlreadyDone):
			writeJSON(w, http.StatusConflict, apiError{Error: "validation_evaluation_already_terminal"})
		case errors.Is(err, app.ErrInvalidValidationDispatch), errors.Is(err, domain.ErrInvalidExperiment):
			writeJSON(w, http.StatusUnprocessableEntity, apiError{Error: "validation_manifest_rejected"})
		default:
			writeJSON(w, http.StatusServiceUnavailable, apiError{Error: "validation_manifest_persistence_failed"})
		}
		return
	}
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	w.Header().Set("Cache-Control", "private, no-store")
	writeJSON(w, status, createValidationManifestResponse{
		ExperimentID: experimentID, ProtocolFingerprint: manifest.ProtocolFingerprint,
		EvaluationID: manifest.EvaluationID, ManifestFingerprint: manifest.Fingerprint,
		InputFingerprint: manifest.InputFingerprint, ParameterFingerprint: manifest.ParameterFingerprint,
		Role: manifest.Role, WindowID: manifest.WindowID, Created: created,
	})
}

func (h *ValidationSubmissionHandler) submitEvaluation(w http.ResponseWriter, r *http.Request, experimentID, protocolFingerprint string) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeJSON(w, http.StatusMethodNotAllowed, apiError{Error: "method_not_allowed"})
		return
	}
	var body submitValidationEvaluationRequest
	if !decodeStrictJSON(w, r, 8*1024, &body) {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid_validation_evaluation_request"})
		return
	}
	if !canonicalValidationEvaluationID(body.EvaluationID) ||
		body.MaxAttempts < 0 || body.MaxAttempts > 100 {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid_validation_evaluation_request"})
		return
	}
	result, err := h.service.SubmitEvaluation(r.Context(), app.ValidationEvaluationSubmissionRequest{
		ExperimentID: experimentID, ProtocolFingerprint: protocolFingerprint,
		EvaluationID: body.EvaluationID, MaxAttempts: body.MaxAttempts,
	})
	if err != nil {
		switch {
		case errors.Is(err, database.ErrValidationProtocolNotFound):
			writeJSON(w, http.StatusNotFound, apiError{Error: "validation_protocol_not_found"})
		case errors.Is(err, database.ErrValidationManifestNotFound):
			writeJSON(w, http.StatusNotFound, apiError{Error: "validation_manifest_not_found"})
		case errors.Is(err, database.ErrExperimentNotFound):
			writeJSON(w, http.StatusNotFound, apiError{Error: "experiment_not_found"})
		case errors.Is(err, database.ErrValidationRecordConflict):
			writeJSON(w, http.StatusConflict, apiError{Error: "validation_manifest_conflict"})
		case errors.Is(err, app.ErrInvalidValidationDispatch), errors.Is(err, domain.ErrInvalidExperiment):
			writeJSON(w, http.StatusUnprocessableEntity, apiError{Error: "validation_evaluation_rejected"})
		case errors.Is(err, jobs.ErrQueueFull):
			writeJSON(w, http.StatusTooManyRequests, apiError{Error: "validation_queue_full"})
		default:
			writeJSON(w, http.StatusServiceUnavailable, apiError{Error: "validation_evaluation_submission_failed"})
		}
		return
	}
	status := http.StatusOK
	if result.Created {
		status = http.StatusAccepted
	}
	w.Header().Set("Cache-Control", "private, no-store")
	writeJSON(w, status, submitValidationEvaluationResponse{
		ExperimentID: experimentID, EvaluationID: result.Manifest.EvaluationID,
		ProtocolFingerprint: result.Manifest.ProtocolFingerprint,
		ManifestFingerprint: result.Manifest.Fingerprint, InputFingerprint: result.Manifest.InputFingerprint,
		ParameterFingerprint: result.Manifest.ParameterFingerprint, Role: result.Manifest.Role,
		WindowID: result.Manifest.WindowID, QueueJobID: result.Dispatch.Job.ID,
		QueueStatus: result.Dispatch.Job.Status, AttemptNumber: result.Dispatch.Attempt.AttemptNumber,
		Created: result.Created,
	})
}

func decodeStrictJSON(w http.ResponseWriter, r *http.Request, limit int64, target any) bool {
	defer r.Body.Close()
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return false
	}
	var trailing any
	return errors.Is(decoder.Decode(&trailing), io.EOF)
}

func canonicalValidationEvaluationID(value string) bool {
	const prefix = "evaluation_"
	return len(value) == len(prefix)+64 && strings.HasPrefix(value, prefix) &&
		canonicalFingerprint(strings.TrimPrefix(value, prefix))
}
