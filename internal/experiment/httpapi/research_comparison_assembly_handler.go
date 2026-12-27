package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	app "github.com/Fatih918/crypto-tools/internal/application/experiment"
)

type researchComparisonAssembler interface {
	Assemble(context.Context, app.AssembleResearchComparisonRequest) (app.AssembleResearchComparisonResult, error)
}

// ResearchComparisonAssemblyHandler accepts immutable evidence references only.
// All source metadata and metrics are resolved by the application service.
type ResearchComparisonAssemblyHandler struct {
	assembler researchComparisonAssembler
}

func NewResearchComparisonAssemblyHandler(assembler researchComparisonAssembler) http.Handler {
	return &ResearchComparisonAssemblyHandler{assembler: assembler}
}

type researchComparisonAssemblyRequest struct {
	Sources []app.ComparisonEvidenceReference `json:"sources"`
}

type researchComparisonAssemblyResponse struct {
	ExperimentID        string `json:"experiment_id"`
	CohortFingerprint   string `json:"cohort_fingerprint"`
	ArtifactFingerprint string `json:"artifact_fingerprint"`
	SourceCount         int    `json:"source_count"`
	Created             bool   `json:"created"`
}

func (h *ResearchComparisonAssemblyHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	const prefix = "/api/v1/experiments/"
	remainder := strings.TrimPrefix(r.URL.Path, prefix)
	parts := strings.Split(remainder, "/")
	if remainder == r.URL.Path || len(parts) != 3 || parts[1] != "comparisons" ||
		parts[2] != "assemble" || !canonicalUUID(parts[0]) {
		writeJSON(w, http.StatusNotFound, apiError{Error: "not_found"})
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
	if h == nil || h.assembler == nil {
		writeJSON(w, http.StatusServiceUnavailable, apiError{Error: "research_comparison_assembly_unavailable"})
		return
	}

	defer r.Body.Close()
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16*1024))
	decoder.DisallowUnknownFields()
	var body researchComparisonAssemblyRequest
	if err := decoder.Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid_research_comparison_request"})
		return
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid_research_comparison_request"})
		return
	}
	if len(body.Sources) < 2 || len(body.Sources) > 256 {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid_research_comparison_sources"})
		return
	}

	result, err := h.assembler.Assemble(r.Context(), app.AssembleResearchComparisonRequest{
		ExperimentID: parts[0],
		Sources:      body.Sources,
	})
	if err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, apiError{Error: "research_comparison_assembly_rejected"})
		return
	}

	status := http.StatusOK
	if result.Created {
		status = http.StatusCreated
	}
	w.Header().Set("Cache-Control", "private, no-store")
	writeJSON(w, status, researchComparisonAssemblyResponse{
		ExperimentID: parts[0], CohortFingerprint: result.Artifact.Cohort.Fingerprint,
		ArtifactFingerprint: result.Artifact.Fingerprint,
		SourceCount:         result.Artifact.Report.SourceCount, Created: result.Created,
	})
}
