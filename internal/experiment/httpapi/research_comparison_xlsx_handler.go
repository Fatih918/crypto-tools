package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/Fatih918/crypto-tools/internal/experiment"
	"github.com/Fatih918/crypto-tools/internal/experiment/comparisonxlsx"
	"github.com/Fatih918/crypto-tools/internal/platform/database"
)

const comparisonXLSXContentType = "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"

type researchComparisonXLSXReader interface {
	Get(context.Context, string, string) (experiment.ResearchComparisonReportArtifact, error)
}

// ResearchComparisonXLSXHandler exports only the artifact returned by the
// repository integrity-verifying read path.
type ResearchComparisonXLSXHandler struct {
	reader researchComparisonXLSXReader
}

func NewResearchComparisonXLSXHandler(reader researchComparisonXLSXReader) http.Handler {
	return &ResearchComparisonXLSXHandler{reader: reader}
}

func (h *ResearchComparisonXLSXHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	const prefix = "/api/v1/experiments/"
	remainder := strings.TrimPrefix(r.URL.Path, prefix)
	parts := strings.Split(remainder, "/")
	if remainder == r.URL.Path || len(parts) != 4 || parts[1] != "comparisons" ||
		parts[3] != "report.xlsx" || !canonicalUUID(parts[0]) || !canonicalFingerprint(parts[2]) {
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
		writeJSON(w, http.StatusServiceUnavailable, apiError{Error: "research_comparison_export_unavailable"})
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
			writeJSON(w, http.StatusServiceUnavailable, apiError{Error: "research_comparison_export_unavailable"})
		}
		return
	}
	if artifact.Cohort.Fingerprint != parts[2] {
		writeJSON(w, http.StatusNotFound, apiError{Error: "research_comparison_report_not_found"})
		return
	}
	workbook, err := comparisonxlsx.Generate(artifact, parts[0])
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "research_comparison_export_failed"})
		return
	}
	filename := fmt.Sprintf("cip-comparison-%s-%s.xlsx", parts[0], parts[2][:12])
	w.Header().Set("Content-Type", comparisonXLSXContentType)
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", filename))
	w.Header().Set("Content-Length", fmt.Sprintf("%d", len(workbook)))
	w.Header().Set("ETag", fmt.Sprintf("%q", artifact.Fingerprint))
	w.Header().Set("X-Artifact-SHA256", artifact.Fingerprint)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "private, no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(workbook)
}
