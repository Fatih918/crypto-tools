package httpapi

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"

	app "github.com/Fatih918/crypto-tools/internal/application/experiment"
	"github.com/Fatih918/crypto-tools/internal/experiment"
	"github.com/Fatih918/crypto-tools/internal/platform/database"
)

type validationReportAssembler interface {
	Assemble(context.Context, string, string) (app.AssembleValidationReportResult, error)
}
type validationReportArtifactReader interface {
	Get(context.Context, string, string) (experiment.ValidationReportArtifact, error)
}
type ValidationReportHandler struct {
	assembler validationReportAssembler
	reader    validationReportArtifactReader
}

func NewValidationReportHandler(assembler validationReportAssembler, reader validationReportArtifactReader) http.Handler {
	return &ValidationReportHandler{assembler: assembler, reader: reader}
}
func (h *ValidationReportHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	const prefix = "/api/v1/experiments/"
	parts := strings.Split(strings.TrimPrefix(r.URL.Path, prefix), "/")
	if (len(parts) != 4 && len(parts) != 5) || parts[0] == "" || !canonicalUUID(parts[0]) || parts[1] != "validation-protocols" ||
		!canonicalFingerprint(parts[2]) || parts[3] != "report" || (len(parts) == 5 && parts[4] != "assemble") {
		writeJSON(w, http.StatusNotFound, apiError{Error: "not_found"})
		return
	}
	if r.URL.RawQuery != "" {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "unexpected_query_parameters"})
		return
	}
	if len(parts) == 5 {
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			writeJSON(w, http.StatusMethodNotAllowed, apiError{Error: "method_not_allowed"})
			return
		}
		if h == nil || h.assembler == nil {
			writeJSON(w, http.StatusServiceUnavailable, apiError{Error: "validation_report_assembly_unavailable"})
			return
		}
		body, err := io.ReadAll(io.LimitReader(r.Body, 2))
		if err != nil || len(body) > 0 {
			writeJSON(w, http.StatusBadRequest, apiError{Error: "request_body_must_be_empty"})
			return
		}
		result, err := h.assembler.Assemble(r.Context(), parts[0], parts[2])
		if err != nil {
			writeValidationReportError(w, err)
			return
		}
		w.Header().Set("Cache-Control", "private, no-store")
		status := http.StatusCreated
		if !result.Created {
			status = http.StatusOK
		}
		writeJSON(w, status, validationReportResponse{ExperimentID: parts[0], Artifact: result.Artifact})
		return
	}
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		writeJSON(w, http.StatusMethodNotAllowed, apiError{Error: "method_not_allowed"})
		return
	}
	if h == nil || h.reader == nil {
		writeJSON(w, http.StatusServiceUnavailable, apiError{Error: "validation_report_unavailable"})
		return
	}
	artifact, err := h.reader.Get(r.Context(), parts[0], parts[2])
	if err != nil {
		writeValidationReportError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	writeJSON(w, http.StatusOK, validationReportResponse{ExperimentID: parts[0], Artifact: artifact})
}

type validationReportResponse struct {
	ExperimentID string                              `json:"experiment_id"`
	Artifact     experiment.ValidationReportArtifact `json:"artifact"`
}

func writeValidationReportError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, database.ErrValidationReportNotFound), errors.Is(err, database.ErrValidationProtocolNotFound):
		writeJSON(w, http.StatusNotFound, apiError{Error: "validation_report_not_found"})
	case errors.Is(err, database.ErrInvalidValidationReport), errors.Is(err, database.ErrInvalidValidationRecord):
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "validation_report_integrity_failure"})
	default:
		writeJSON(w, http.StatusServiceUnavailable, apiError{Error: "validation_report_unavailable"})
	}
}
