package httpapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	app "github.com/Fatih918/crypto-tools/internal/application/experiment"
	domain "github.com/Fatih918/crypto-tools/internal/experiment"
)

type comparisonAssemblerStub struct {
	request app.AssembleResearchComparisonRequest
	result  app.AssembleResearchComparisonResult
	err     error
}

func (s *comparisonAssemblerStub) Assemble(_ context.Context, request app.AssembleResearchComparisonRequest) (app.AssembleResearchComparisonResult, error) {
	s.request = request
	return s.result, s.err
}

func TestResearchComparisonAssemblyHandlerAcceptsOnlyEvidenceReferences(t *testing.T) {
	stub := &comparisonAssemblerStub{
		result: app.AssembleResearchComparisonResult{
			Created: true,
			Artifact: domain.ResearchComparisonReportArtifact{
				Cohort:      domain.ResearchComparisonCohort{Fingerprint: strings.Repeat("a", 64)},
				Fingerprint: strings.Repeat("b", 64),
				Report:      domain.ResearchComparisonMetricsReport{SourceCount: 2},
			},
		},
	}
	handler := NewResearchComparisonAssemblyHandler(stub)
	body := `{"sources":[{"kind":"final_test","id":"exec-a"},{"kind":"walk_forward_window_test","id":"exec-b"}]}`
	request := httptest.NewRequest(http.MethodPost, "/api/v1/experiments/123e4567-e89b-12d3-a456-426614174000/comparisons/assemble", strings.NewReader(body))
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusCreated {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	if stub.request.ExperimentID != "123e4567-e89b-12d3-a456-426614174000" ||
		len(stub.request.Sources) != 2 ||
		stub.request.Sources[1].Kind != app.ComparisonWalkForwardEvidence {
		t.Fatalf("unexpected application request: %+v", stub.request)
	}
	if recorder.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatal("assembly response must not be cached")
	}
}

func TestResearchComparisonAssemblyHandlerRejectsUnknownClientMetrics(t *testing.T) {
	handler := NewResearchComparisonAssemblyHandler(&comparisonAssemblerStub{})
	request := httptest.NewRequest(http.MethodPost, "/api/v1/experiments/123e4567-e89b-12d3-a456-426614174000/comparisons/assemble", strings.NewReader(`{"identity":{"dataset_fingerprint":"client"},"sources":[]}`))
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
}

func TestResearchComparisonAssemblyHandlerRejectsWrongMethod(t *testing.T) {
	handler := NewResearchComparisonAssemblyHandler(&comparisonAssemblerStub{})
	request := httptest.NewRequest(http.MethodGet, "/api/v1/experiments/123e4567-e89b-12d3-a456-426614174000/comparisons/assemble", nil)
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d", recorder.Code)
	}
}
