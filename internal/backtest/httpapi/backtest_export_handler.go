package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	exportapp "github.com/Fatih918/crypto-tools/internal/application/export"
	exportdomain "github.com/Fatih918/crypto-tools/internal/backtest/export"
	"github.com/Fatih918/crypto-tools/internal/jobs"
	"github.com/Fatih918/crypto-tools/internal/platform/database"
)

type backtestExportSubmitter interface {
	Submit(context.Context, exportapp.SubmissionRequest) (exportapp.Submission, error)
}

type backtestExportReader interface {
	Get(context.Context, string) (exportdomain.Metadata, error)
}

// BacktestExportHandler exposes asynchronous export submission and bounded
// lifecycle metadata reads. It never generates or reads workbook bytes.
type BacktestExportHandler struct {
	submit backtestExportSubmitter
	reads  backtestExportReader
}

func NewBacktestExportHandler(submitter backtestExportSubmitter, reader backtestExportReader) http.Handler {
	return &BacktestExportHandler{submit: submitter, reads: reader}
}

type submitBacktestExportRequest struct {
	ExportSchemaVersion int `json:"export_schema_version"`
}

type backtestExportResponse struct {
	Data        exportdomain.Metadata `json:"data"`
	DownloadURL string                `json:"download_url,omitempty"`
}

func (h *BacktestExportHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	const prefix = "/api/v1/backtests/"
	parts := strings.Split(strings.TrimPrefix(r.URL.Path, prefix), "/")
	if strings.TrimPrefix(r.URL.Path, prefix) == r.URL.Path || len(parts) < 2 || !canonicalRunID.MatchString(parts[0]) || parts[1] != "exports" {
		writeBacktestJSON(w, http.StatusNotFound, backtestAPIError{Error: "not_found"})
		return
	}
	switch {
	case len(parts) == 2 && r.Method == http.MethodPost:
		h.submitExport(w, r, parts[0])
	case len(parts) == 3 && r.Method == http.MethodGet:
		h.getExport(w, r, parts[0], parts[2])
	case len(parts) == 2 || len(parts) == 3:
		w.Header().Set("Allow", exportAllowedMethods(len(parts)))
		writeBacktestJSON(w, http.StatusMethodNotAllowed, backtestAPIError{Error: "method_not_allowed"})
	default:
		writeBacktestJSON(w, http.StatusNotFound, backtestAPIError{Error: "not_found"})
	}
}

func exportAllowedMethods(parts int) string {
	if parts == 2 {
		return http.MethodPost
	}
	return http.MethodGet
}

func (h *BacktestExportHandler) submitExport(w http.ResponseWriter, r *http.Request, runID string) {
	if h == nil || h.submit == nil {
		writeBacktestJSON(w, http.StatusServiceUnavailable, backtestAPIError{Error: "backtest_export_submission_unavailable"})
		return
	}
	if r.URL.RawQuery != "" {
		writeBacktestJSON(w, http.StatusBadRequest, backtestAPIError{Error: "unexpected_query_parameters"})
		return
	}
	if !isBacktestJSONContentType(r.Header.Get("Content-Type")) {
		writeBacktestJSON(w, http.StatusUnsupportedMediaType, backtestAPIError{Error: "content_type_must_be_application_json"})
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxBacktestSubmissionBytes)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	var request submitBacktestExportRequest
	if err := decoder.Decode(&request); err != nil {
		writeBacktestDecodeError(w, err)
		return
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		writeBacktestJSON(w, http.StatusBadRequest, backtestAPIError{Error: "request_must_contain_one_json_value"})
		return
	}
	if request.ExportSchemaVersion != exportapp.XLSXExportSchemaVersion {
		writeBacktestJSON(w, http.StatusBadRequest, backtestAPIError{Error: "unsupported_export_schema_version"})
		return
	}

	createdAt := time.Now().UTC().Truncate(time.Microsecond)
	submission, err := h.submit.Submit(r.Context(), exportapp.SubmissionRequest{
		RunID: runID, ExportSchemaVersion: request.ExportSchemaVersion,
		CorrelationID: runID, MaxAttempts: 0, CreatedAt: createdAt,
	})
	if err != nil {
		switch {
		case errors.Is(err, exportapp.ErrInvalidSubmission), errors.Is(err, jobs.ErrInvalidRequest),
			errors.Is(err, database.ErrInvalidBacktestExport):
			writeBacktestJSON(w, http.StatusBadRequest, backtestAPIError{Error: "invalid_backtest_export_submission"})
		case errors.Is(err, database.ErrBacktestExportRunUnavailable):
			writeBacktestJSON(w, http.StatusConflict, backtestAPIError{Error: "backtest_result_not_available_for_export"})
		case errors.Is(err, jobs.ErrQueueFull):
			w.Header().Set("Retry-After", "5")
			writeBacktestJSON(w, http.StatusServiceUnavailable, backtestAPIError{Error: "backtest_export_queue_full"})
		default:
			writeBacktestJSON(w, http.StatusInternalServerError, backtestAPIError{Error: "backtest_export_submission_failed"})
		}
		return
	}

	resourceURL := "/api/v1/backtests/" + runID + "/exports/" + submission.Export.ExportID
	w.Header().Set("Location", resourceURL)
	status := http.StatusAccepted
	if submission.Export.Status == exportdomain.StatusAvailable {
		status = http.StatusOK
	} else {
		w.Header().Set("Retry-After", "2")
	}
	writeBacktestJSON(w, status, backtestExportResponse{
		Data:        submission.Export,
		DownloadURL: exportDownloadURL(runID, submission.Export),
	})
}

func (h *BacktestExportHandler) getExport(w http.ResponseWriter, r *http.Request, runID, exportID string) {
	if h == nil || h.reads == nil {
		writeBacktestJSON(w, http.StatusServiceUnavailable, backtestAPIError{Error: "backtest_export_read_unavailable"})
		return
	}
	if r.URL.RawQuery != "" {
		writeBacktestJSON(w, http.StatusBadRequest, backtestAPIError{Error: "unexpected_query_parameters"})
		return
	}
	if !canonicalRunID.MatchString(exportID) {
		writeBacktestJSON(w, http.StatusBadRequest, backtestAPIError{Error: "invalid_backtest_export_id"})
		return
	}
	metadata, err := h.reads.Get(r.Context(), exportID)
	if err != nil {
		if errors.Is(err, database.ErrBacktestExportNotFound) {
			writeBacktestJSON(w, http.StatusNotFound, backtestAPIError{Error: "backtest_export_not_found"})
			return
		}
		writeBacktestJSON(w, http.StatusInternalServerError, backtestAPIError{Error: "backtest_export_read_failed"})
		return
	}
	if metadata.RunID != runID {
		writeBacktestJSON(w, http.StatusNotFound, backtestAPIError{Error: "backtest_export_not_found"})
		return
	}
	writeBacktestJSON(w, http.StatusOK, backtestExportResponse{
		Data:        metadata,
		DownloadURL: exportDownloadURL(runID, metadata),
	})
}

func exportDownloadURL(runID string, metadata exportdomain.Metadata) string {
	if metadata.Status != exportdomain.StatusAvailable {
		return ""
	}
	return "/api/v1/backtests/" + runID + "/exports/" + metadata.ExportID + "/download"
}
