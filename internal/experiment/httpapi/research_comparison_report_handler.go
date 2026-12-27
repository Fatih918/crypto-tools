package httpapi

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/Fatih918/crypto-tools/internal/experiment"
	"github.com/Fatih918/crypto-tools/internal/platform/database"
)

type researchComparisonReportReader interface {
	Get(context.Context, string, string) (experiment.ResearchComparisonReportArtifact, error)
}

// ResearchComparisonReportHandler exposes only persisted comparison artifacts
// returned by the repository's integrity-verifying read path.
type ResearchComparisonReportHandler struct {
	reader researchComparisonReportReader
}

func NewResearchComparisonReportHandler(reader researchComparisonReportReader) http.Handler {
	return &ResearchComparisonReportHandler{reader: reader}
}

type researchComparisonReportResponse struct {
	ExperimentID  string                                     `json:"experiment_id"`
	SchemaVersion int                                        `json:"artifact_schema_version"`
	Fingerprint   string                                     `json:"artifact_fingerprint"`
	Identity      experiment.ResearchComparisonIdentity      `json:"identity"`
	Cohort        experiment.ResearchComparisonCohort        `json:"cohort"`
	Report        experiment.ResearchComparisonMetricsReport `json:"report"`
}

func (h *ResearchComparisonReportHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	const prefix = "/api/v1/experiments/"
	remainder := strings.TrimPrefix(r.URL.Path, prefix)
	parts := strings.Split(remainder, "/")
	if remainder == r.URL.Path || len(parts) != 4 || parts[1] != "comparisons" ||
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
		writeJSON(w, http.StatusServiceUnavailable, apiError{Error: "research_comparison_report_unavailable"})
		return
	}
	artifact, err := h.reader.Get(r.Context(), parts[0], parts[2])
	if err != nil {
		switch {
		case errors.Is(err, database.ErrResearchComparisonReportNotFound):
			writeJSON(w, http.StatusNotFound, apiError{Error: "research_comparison_report_not_found"})
		case errors.Is(err, database.ErrInvalidResearchComparisonReport):
			writeJSON(w, http.StatusInternalServerError, apiError{Error: "research_comparison_report_integrity_failure"})
		default:
			writeJSON(w, http.StatusServiceUnavailable, apiError{Error: "research_comparison_report_unavailable"})
		}
		return
	}
	if artifact.Cohort.Fingerprint != parts[2] {
		writeJSON(w, http.StatusNotFound, apiError{Error: "research_comparison_report_not_found"})
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	writeJSON(w, http.StatusOK, researchComparisonReportResponse{
		ExperimentID: parts[0], SchemaVersion: artifact.SchemaVersion,
		Fingerprint: artifact.Fingerprint, Identity: artifact.Identity,
		Cohort: artifact.Cohort, Report: artifact.Report,
	})
}
