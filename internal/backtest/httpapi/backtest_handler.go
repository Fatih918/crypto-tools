package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"

	app "github.com/Fatih918/crypto-tools/internal/application/backtest"
	domain "github.com/Fatih918/crypto-tools/internal/backtest"
	"github.com/Fatih918/crypto-tools/internal/jobs"
	"github.com/Fatih918/crypto-tools/internal/platform/database"
)

const maxBacktestSubmissionBytes = 1 << 20

var canonicalRunID = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[1-8][0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

type submitter interface {
	Submit(context.Context, app.SubmissionRequest) (app.Submission, error)
}

type runReader interface {
	Get(context.Context, string) (domain.BacktestRunManifest, error)
}

type backtestCanceller interface {
	Cancel(context.Context, string, time.Time) (app.CancellationResult, error)
}

// BacktestHandler exposes bounded submission and lifecycle-read operations.
// It never reads candle history or executes a simulation.
type BacktestHandler struct {
	submit submitter
	runs   runReader
	cancel backtestCanceller
}

func NewBacktestHandler(service submitter, reader runReader, cancellation ...backtestCanceller) http.Handler {
	handler := &BacktestHandler{submit: service, runs: reader}
	if len(cancellation) > 0 {
		handler.cancel = cancellation[0]
	}
	return handler
}

type submitBacktestRequest struct {
	RunID string                              `json:"run_id"`
	Input domain.BacktestReproducibilityInput `json:"input"`
}

type submitBacktestResponse struct {
	Data submitBacktestData `json:"data"`
}

type submitBacktestData struct {
	RunID            string                   `json:"run_id"`
	JobID            string                   `json:"job_id"`
	Status           domain.BacktestRunStatus `json:"status"`
	JobStatus        string                   `json:"job_status"`
	InputFingerprint string                   `json:"input_fingerprint"`
	CreatedAt        time.Time                `json:"created_at"`
}

type backtestRunResponse struct {
	Data domain.BacktestRunManifest `json:"data"`
}

type backtestAPIError struct {
	Error string `json:"error"`
}

func (h *BacktestHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	const collectionPath = "/api/v1/backtests"
	switch {
	case r.Method == http.MethodPost && r.URL.Path == collectionPath:
		h.submitRun(w, r)
	case (r.Method == http.MethodGet || r.Method == http.MethodDelete) && strings.HasPrefix(r.URL.Path, collectionPath+"/"):
		if r.Method == http.MethodDelete {
			h.cancelRun(w, r, collectionPath)
		} else {
			h.getRun(w, r, collectionPath)
		}
	default:
		writeBacktestJSON(w, http.StatusNotFound, backtestAPIError{Error: "not_found"})
	}
}

func (h *BacktestHandler) submitRun(w http.ResponseWriter, r *http.Request) {
	if h == nil || h.submit == nil {
		writeBacktestJSON(w, http.StatusServiceUnavailable, backtestAPIError{Error: "backtest_submission_unavailable"})
		return
	}
	if !isBacktestJSONContentType(r.Header.Get("Content-Type")) {
		writeBacktestJSON(w, http.StatusUnsupportedMediaType, backtestAPIError{Error: "content_type_must_be_application_json"})
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxBacktestSubmissionBytes)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	var request submitBacktestRequest
	if err := decoder.Decode(&request); err != nil {
		writeBacktestDecodeError(w, err)
		return
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		writeBacktestJSON(w, http.StatusBadRequest, backtestAPIError{Error: "request_must_contain_one_json_value"})
		return
	}
	if !canonicalRunID.MatchString(request.RunID) {
		writeBacktestJSON(w, http.StatusBadRequest, backtestAPIError{Error: "invalid_backtest_run_id"})
		return
	}
	if err := domain.ValidateBacktestEngineVersion(request.Input.EngineVersion); err != nil {
		writeBacktestJSON(w, http.StatusBadRequest, backtestAPIError{Error: "unsupported_backtest_engine_version"})
		return
	}
	fingerprint, err := domain.FingerprintBacktestInput(request.Input)
	if err != nil {
		writeBacktestJSON(w, http.StatusBadRequest, backtestAPIError{Error: "invalid_backtest_input"})
		return
	}
	createdAt := time.Now().UTC().Truncate(time.Microsecond)
	manifest := domain.BacktestRunManifest{
		SchemaVersion:    domain.BacktestRunManifestSchemaVersion,
		RunID:            request.RunID,
		Input:            request.Input,
		InputFingerprint: fingerprint,
		Status:           domain.BacktestRunQueued,
		CreatedAt:        createdAt,
		Warnings:         []string{},
		MissingData:      []domain.BacktestMissingData{},
	}
	// The queue correlation column is a UUID. Use the canonical run ID;
	// request tracing remains available independently through X-Request-ID.
	submission, err := h.submit.Submit(r.Context(), app.SubmissionRequest{
		Manifest:      manifest,
		CorrelationID: request.RunID,
	})
	if err != nil {
		switch {
		case errors.Is(err, app.ErrInvalidSubmission):
			writeBacktestJSON(w, http.StatusBadRequest, backtestAPIError{Error: "invalid_backtest_submission"})
		case errors.Is(err, database.ErrBacktestRunConflict):
			writeBacktestJSON(w, http.StatusConflict, backtestAPIError{Error: "backtest_run_already_exists"})
		case errors.Is(err, jobs.ErrQueueFull):
			writeBacktestJSON(w, http.StatusServiceUnavailable, backtestAPIError{Error: "backtest_queue_full"})
		default:
			writeBacktestJSON(w, http.StatusInternalServerError, backtestAPIError{Error: "backtest_submission_failed"})
		}
		return
	}
	w.Header().Set("Location", "/api/v1/backtests/"+submission.RunID)
	writeBacktestJSON(w, http.StatusAccepted, submitBacktestResponse{Data: submitBacktestData{
		RunID:            submission.RunID,
		JobID:            submission.JobID,
		Status:           submission.Status,
		JobStatus:        submission.JobState,
		InputFingerprint: fingerprint,
		CreatedAt:        createdAt,
	}})
}

type cancelBacktestResponse struct {
	Data struct {
		RunID string `json:"run_id"`
		State string `json:"state"`
	} `json:"data"`
}

func (h *BacktestHandler) cancelRun(w http.ResponseWriter, r *http.Request, collectionPath string) {
	if h == nil || h.cancel == nil {
		writeBacktestJSON(w, http.StatusServiceUnavailable, backtestAPIError{Error: "backtest_cancellation_unavailable"})
		return
	}
	runID := strings.TrimPrefix(r.URL.Path, collectionPath+"/")
	if strings.Contains(runID, "/") || !canonicalRunID.MatchString(runID) {
		writeBacktestJSON(w, http.StatusBadRequest, backtestAPIError{Error: "invalid_backtest_run_id"})
		return
	}
	result, err := h.cancel.Cancel(r.Context(), runID, time.Now().UTC().Truncate(time.Microsecond))
	if err != nil {
		switch {
		case errors.Is(err, app.ErrBacktestCancellationNotFound):
			writeBacktestJSON(w, http.StatusNotFound, backtestAPIError{Error: "backtest_run_not_found"})
		case errors.Is(err, app.ErrBacktestCancellationConflict):
			writeBacktestJSON(w, http.StatusConflict, backtestAPIError{Error: "backtest_run_terminal"})
		case errors.Is(err, app.ErrInvalidBacktestCancellation):
			writeBacktestJSON(w, http.StatusBadRequest, backtestAPIError{Error: "invalid_backtest_cancellation"})
		default:
			writeBacktestJSON(w, http.StatusInternalServerError, backtestAPIError{Error: "backtest_cancellation_failed"})
		}
		return
	}
	status := http.StatusAccepted
	if result.State == "cancelled" {
		status = http.StatusOK
	}
	response := cancelBacktestResponse{}
	response.Data.RunID = result.RunID
	response.Data.State = result.State
	writeBacktestJSON(w, status, response)
}

func (h *BacktestHandler) getRun(w http.ResponseWriter, r *http.Request, collectionPath string) {
	if h == nil || h.runs == nil {
		writeBacktestJSON(w, http.StatusServiceUnavailable, backtestAPIError{Error: "backtest_read_unavailable"})
		return
	}
	runID := strings.TrimPrefix(r.URL.Path, collectionPath+"/")
	if strings.Contains(runID, "/") || !canonicalRunID.MatchString(runID) {
		writeBacktestJSON(w, http.StatusBadRequest, backtestAPIError{Error: "invalid_backtest_run_id"})
		return
	}
	manifest, err := h.runs.Get(r.Context(), runID)
	if err != nil {
		if errors.Is(err, database.ErrBacktestRunNotFound) {
			writeBacktestJSON(w, http.StatusNotFound, backtestAPIError{Error: "backtest_run_not_found"})
			return
		}
		writeBacktestJSON(w, http.StatusInternalServerError, backtestAPIError{Error: "backtest_run_read_failed"})
		return
	}
	writeBacktestJSON(w, http.StatusOK, backtestRunResponse{Data: manifest})
}

func isBacktestJSONContentType(value string) bool {
	mediaType := strings.TrimSpace(strings.Split(value, ";")[0])
	return strings.EqualFold(mediaType, "application/json")
}

func writeBacktestDecodeError(w http.ResponseWriter, err error) {
	var maxBytes *http.MaxBytesError
	if errors.As(err, &maxBytes) {
		writeBacktestJSON(w, http.StatusRequestEntityTooLarge, backtestAPIError{Error: "request_body_too_large"})
		return
	}
	writeBacktestJSON(w, http.StatusBadRequest, backtestAPIError{Error: "invalid_json"})
}

func writeBacktestJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
